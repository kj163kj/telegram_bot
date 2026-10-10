package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"telegram-verify/go-backend/internal/auth"
	webutil "telegram-verify/go-backend/internal/web"
)

type passkeyUser struct {
	admin       auth.Admin
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte   { return []byte(strconv.FormatInt(u.admin.ID, 10)) }
func (u passkeyUser) WebAuthnName() string { return u.admin.Username }
func (u passkeyUser) WebAuthnDisplayName() string {
	if u.admin.DisplayName != "" {
		return u.admin.DisplayName
	}
	return u.admin.Username
}
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }
func (u passkeyUser) WebAuthnIcon() string                       { return "" }

type passkeyCredentialRow struct {
	ID           int64
	CredentialID string
	PublicKey    []byte
	SignCount    uint32
	Transports   []protocol.AuthenticatorTransport
}

func (s *Server) webAuthn(ctx context.Context) (*webauthn.WebAuthn, error) {
	siteURL, err := s.store.Setting(ctx, "site_url", s.cfg.FrontendOrigin)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(strings.TrimRight(siteURL, "/"))
	if err != nil || parsed.Hostname() == "" {
		return nil, errors.New("site_url is invalid")
	}
	origin := parsed.Scheme + "://" + parsed.Host
	return webauthn.New(&webauthn.Config{RPDisplayName: "nmVerify Admin", RPID: parsed.Hostname(), RPOrigins: []string{origin}})
}

func (s *Server) passkeyUser(ctx context.Context, admin auth.Admin) (passkeyUser, []passkeyCredentialRow, error) {
	rows, err := s.store.DB().Query(ctx, "SELECT id,credential_id,public_key,COALESCE(sign_count,0),COALESCE(transports_json,'[]') FROM admin_passkeys WHERE admin_id=?", admin.ID)
	if err != nil {
		return passkeyUser{}, nil, err
	}
	defer rows.Close()
	credentials := make([]webauthn.Credential, 0)
	stored := make([]passkeyCredentialRow, 0)
	for rows.Next() {
		var item passkeyCredentialRow
		var signCount uint64
		var transportsJSON string
		if err := rows.Scan(&item.ID, &item.CredentialID, &item.PublicKey, &signCount, &transportsJSON); err != nil {
			return passkeyUser{}, nil, err
		}
		credentialID, err := decodeBase64URL(item.CredentialID)
		if err != nil {
			continue
		}
		_ = json.Unmarshal([]byte(transportsJSON), &item.Transports)
		item.SignCount = uint32(signCount)
		credentials = append(credentials, webauthn.Credential{ID: credentialID, PublicKey: item.PublicKey, Transport: item.Transports, Authenticator: webauthn.Authenticator{SignCount: item.SignCount}})
		stored = append(stored, item)
	}
	return passkeyUser{admin: admin, credentials: credentials}, stored, rows.Err()
}

func (s *Server) listPasskeys(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.QueryMaps(r.Context(), "SELECT id,name,created_at,last_used_at FROM admin_passkeys WHERE admin_id=? ORDER BY id DESC", currentAdmin(r).ID)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) passkeyRegistrationOptions(w http.ResponseWriter, r *http.Request) {
	if !auth.Recent(r.Context()) {
		webutil.Detail(w, http.StatusForbidden, "recent_authentication_required")
		return
	}
	admin := currentAdmin(r)
	user, _, err := s.passkeyUser(r.Context(), admin)
	if err != nil {
		internalError(w, err)
		return
	}
	manager, err := s.webAuthn(r.Context())
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	options, session, err := manager.BeginRegistration(user, webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
		ResidentKey:      protocol.ResidentKeyRequirementPreferred,
		UserVerification: protocol.VerificationRequired,
	}))
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, err.Error())
		return
	}
	challengeID, err := s.storePasskeyChallenge(r.Context(), admin.ID, "register", session.Challenge)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"challenge_id": challengeID, "public_key": options.Response})
}

type passkeyRegistrationRequest struct {
	ChallengeID string         `json:"challenge_id"`
	Name        string         `json:"name"`
	Credential  map[string]any `json:"credential"`
}

func (s *Server) passkeyRegistrationVerify(w http.ResponseWriter, r *http.Request) {
	if !auth.Recent(r.Context()) {
		webutil.Detail(w, http.StatusForbidden, "recent_authentication_required")
		return
	}
	var payload passkeyRegistrationRequest
	if !decode(w, r, &payload) {
		return
	}
	admin := currentAdmin(r)
	challenge, err := s.consumePasskeyChallenge(r.Context(), payload.ChallengeID, "register", admin.ID)
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, "Passkey binding failed")
		return
	}
	user, _, err := s.passkeyUser(r.Context(), admin)
	if err != nil {
		internalError(w, err)
		return
	}
	manager, err := s.webAuthn(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	session := webauthn.SessionData{Challenge: challenge, UserID: user.WebAuthnID(), Expires: time.Now().Add(5 * time.Minute), UserVerification: protocol.VerificationRequired}
	request, err := credentialRequest(payload.Credential)
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, "Passkey binding failed")
		return
	}
	credential, err := manager.FinishRegistration(user, session, request)
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, "Passkey binding failed")
		return
	}
	credentialID := base64.RawURLEncoding.EncodeToString(credential.ID)
	transports, _ := json.Marshal(credential.Transport)
	name := truncate(strings.TrimSpace(payload.Name), 255)
	if name == "" {
		name = "Passkey"
	}
	result, err := s.store.DB().Exec(r.Context(), `INSERT INTO admin_passkeys (admin_id,credential_id,public_key,sign_count,name,transports_json) VALUES (?,?,?,?,?,?)`, admin.ID, credentialID, credential.PublicKey, credential.Authenticator.SignCount, name, string(transports))
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, "Passkey is already bound to another account")
		return
	}
	id, _ := result.LastInsertId()
	if id == 0 {
		_ = s.store.DB().QueryRowContext(r.Context(), "SELECT id FROM admin_passkeys WHERE credential_id=?", credentialID).Scan(&id)
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"id": id})
}

type passkeyLoginOptionsRequest struct {
	Username string `json:"username"`
}

func (s *Server) passkeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	var payload passkeyLoginOptionsRequest
	if !decode(w, r, &payload) {
		return
	}
	if !s.allowPasswordLogin(r, payload.Username) {
		webutil.Detail(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}
	admin, err := s.store.AdminByUsername(r.Context(), payload.Username)
	if err != nil {
		internalError(w, err)
		return
	}
	if admin == nil || !admin.Active || !admin.FirstLoginCompleted {
		webutil.Detail(w, http.StatusBadRequest, "Passkey login is unavailable")
		return
	}
	user, _, err := s.passkeyUser(r.Context(), *admin)
	if err != nil || len(user.credentials) == 0 {
		webutil.Detail(w, http.StatusBadRequest, "Passkey login is unavailable")
		return
	}
	manager, err := s.webAuthn(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	options, session, err := manager.BeginLogin(user)
	if err != nil {
		webutil.Detail(w, http.StatusBadRequest, "Passkey login is unavailable")
		return
	}
	challengeID, err := s.storePasskeyChallenge(r.Context(), admin.ID, "authenticate", session.Challenge)
	if err != nil {
		internalError(w, err)
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"challenge_id": challengeID, "public_key": options.Response})
}

type passkeyLoginVerifyRequest struct {
	ChallengeID string         `json:"challenge_id"`
	Credential  map[string]any `json:"credential"`
}

func (s *Server) passkeyLoginVerify(w http.ResponseWriter, r *http.Request) {
	if !s.allowPasswordLogin(r, "passkey:"+r.RemoteAddr) {
		webutil.Detail(w, http.StatusTooManyRequests, "Too many login attempts")
		return
	}
	var payload passkeyLoginVerifyRequest
	if !decode(w, r, &payload) {
		return
	}
	adminID, challenge, err := s.consumeAuthenticationChallenge(r.Context(), payload.ChallengeID)
	if err != nil {
		webutil.Detail(w, http.StatusUnauthorized, "Passkey verification failed")
		return
	}
	admin, err := s.store.AdminByID(r.Context(), adminID)
	if err != nil || admin == nil || !admin.Active {
		webutil.Detail(w, http.StatusUnauthorized, "Passkey verification failed")
		return
	}
	user, _, err := s.passkeyUser(r.Context(), *admin)
	if err != nil {
		internalError(w, err)
		return
	}
	manager, err := s.webAuthn(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	allowed := make([][]byte, 0, len(user.credentials))
	for _, item := range user.credentials {
		allowed = append(allowed, item.ID)
	}
	session := webauthn.SessionData{Challenge: challenge, UserID: user.WebAuthnID(), AllowedCredentialIDs: allowed, Expires: time.Now().Add(5 * time.Minute), UserVerification: protocol.VerificationRequired}
	request, err := credentialRequest(payload.Credential)
	if err != nil {
		webutil.Detail(w, http.StatusUnauthorized, "Passkey verification failed")
		return
	}
	credential, err := manager.FinishLogin(user, session, request)
	if err != nil {
		webutil.Detail(w, http.StatusUnauthorized, "Passkey verification failed")
		return
	}
	credentialID := base64.RawURLEncoding.EncodeToString(credential.ID)
	_, _ = s.store.DB().Exec(r.Context(), "UPDATE admin_passkeys SET sign_count=?,last_used_at=NOW() WHERE admin_id=? AND credential_id=?", credential.Authenticator.SignCount, admin.ID, credentialID)
	s.writeLogin(w, r.Context(), *admin, false)
}

func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request) {
	if !auth.Recent(r.Context()) {
		webutil.Detail(w, http.StatusForbidden, "recent_authentication_required")
		return
	}
	id, ok := pathInt64(w, r, "passkeyID")
	if !ok {
		return
	}
	result, err := s.store.DB().Exec(r.Context(), "DELETE FROM admin_passkeys WHERE id=? AND admin_id=?", id, currentAdmin(r).ID)
	if err != nil {
		internalError(w, err)
		return
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		webutil.Detail(w, http.StatusNotFound, "Passkey not found")
		return
	}
	webutil.JSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) storePasskeyChallenge(ctx context.Context, adminID int64, purpose, challenge string) (string, error) {
	idBytes := make([]byte, 32)
	if _, err := rand.Read(idBytes); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(idBytes)
	err := s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_passkey_challenges WHERE expires_at<=NOW()"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO admin_passkey_challenges (id,admin_id,purpose,challenge,expires_at) VALUES (?,?,?,?,?)", id, adminID, purpose, challenge, time.Now().UTC().Add(5*time.Minute))
		return err
	})
	return id, err
}

func (s *Server) consumePasskeyChallenge(ctx context.Context, id, purpose string, expectedAdmin int64) (string, error) {
	adminID, challenge, err := s.consumeAuthenticationChallengePurpose(ctx, id, purpose)
	if err != nil || adminID != expectedAdmin {
		return "", errors.New("Passkey challenge is invalid or expired")
	}
	return challenge, nil
}
func (s *Server) consumeAuthenticationChallenge(ctx context.Context, id string) (int64, string, error) {
	return s.consumeAuthenticationChallengePurpose(ctx, id, "authenticate")
}
func (s *Server) consumeAuthenticationChallengePurpose(ctx context.Context, id, purpose string) (int64, string, error) {
	var adminID int64
	var challenge string
	err := s.store.DB().InTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT admin_id,challenge FROM admin_passkey_challenges WHERE id=? AND purpose=? AND expires_at>NOW() FOR UPDATE", id, purpose).Scan(&adminID, &challenge); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM admin_passkey_challenges WHERE id=? AND purpose=?", id, purpose)
		if err != nil {
			return err
		}
		changed, _ := result.RowsAffected()
		if changed != 1 {
			return errors.New("challenge already used")
		}
		return nil
	})
	return adminID, challenge, err
}

func credentialRequest(payload map[string]any) (*http.Request, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequest(http.MethodPost, "https://webauthn.local", bytes.NewReader(body))
	if err == nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return request, err
}
func decodeBase64URL(value string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(value, "="))
}
