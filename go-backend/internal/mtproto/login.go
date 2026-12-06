package mtproto

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// LoginError is a login failure to show to the administrator.
type LoginError struct{ Message string }

func (e LoginError) Error() string { return e.Message }

var (
	apiHashPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
	phonePattern   = regexp.MustCompile(`^\+[1-9][0-9]{6,15}$`)
	codePattern    = regexp.MustCompile(`^[0-9]{4,8}$`)
)

// loginTimeout bounds one login step, including connecting to Telegram.
const loginTimeout = 45 * time.Second

// SendCode saves new credentials and asks Telegram to send a login code to
// the account. Any earlier login of the service is replaced.
func (s *Service) SendCode(ctx context.Context, apiID int, apiHash, phone string) error {
	apiHash, phone = strings.TrimSpace(apiHash), strings.ReplaceAll(strings.TrimSpace(phone), " ", "")
	switch {
	case apiID <= 0:
		return LoginError{"api_id 必须是正整数"}
	case !apiHashPattern.MatchString(apiHash):
		return LoginError{"api_hash 应为 32 位十六进制字符"}
	case !phonePattern.MatchString(phone):
		return LoginError{"手机号需带国际区号，例如 +8613800000000"}
	}
	release, err := s.lock(ctx, 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	if err := s.store.begin(ctx, apiID, apiHash, phone); err != nil {
		return err
	}
	account, err := s.store.load(ctx)
	if err != nil {
		return err
	}
	return s.step(ctx, account, func(ctx context.Context, client *telegram.Client) error {
		sent, err := client.Auth().SendCode(ctx, phone, auth.SendCodeOptions{})
		if err != nil {
			return err
		}
		code, ok := sent.(*tg.AuthSentCode)
		if !ok {
			return LoginError{"Telegram 没有发送验证码，请稍后重试"}
		}
		return s.store.codeSent(ctx, code.PhoneCodeHash)
	})
}

// SignIn completes the login with the code Telegram sent. It reports
// StatusPasswordNeeded when the account has two-step verification.
func (s *Service) SignIn(ctx context.Context, code string) (string, error) {
	code = strings.TrimSpace(code)
	if !codePattern.MatchString(code) {
		return "", LoginError{"验证码应为 4 到 8 位数字"}
	}
	release, err := s.lock(ctx, 5*time.Second)
	if err != nil {
		return "", err
	}
	defer release()
	account, err := s.store.load(ctx)
	if err != nil {
		return "", err
	}
	if account.Status != StatusCodeSent || account.codeHash == "" {
		return "", LoginError{"请先获取验证码"}
	}
	status := StatusActive
	err = s.step(ctx, account, func(ctx context.Context, client *telegram.Client) error {
		authorization, err := client.Auth().SignIn(ctx, account.Phone, code, account.codeHash)
		if errors.Is(err, auth.ErrPasswordAuthNeeded) {
			status = StatusPasswordNeeded
			return s.store.setStatus(ctx, StatusPasswordNeeded)
		}
		if err != nil {
			return err
		}
		return s.activate(ctx, authorization)
	})
	return status, err
}

// Password completes a login that needs the two-step verification password.
func (s *Service) Password(ctx context.Context, password string) error {
	if password == "" {
		return LoginError{"请输入两步验证密码"}
	}
	release, err := s.lock(ctx, 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	account, err := s.store.load(ctx)
	if err != nil {
		return err
	}
	if account.Status != StatusPasswordNeeded {
		return LoginError{"当前不需要两步验证密码"}
	}
	return s.step(ctx, account, func(ctx context.Context, client *telegram.Client) error {
		authorization, err := client.Auth().Password(ctx, password)
		if err != nil {
			return err
		}
		return s.activate(ctx, authorization)
	})
}

// Logout ends the session at Telegram (best effort) and forgets it.
func (s *Service) Logout(ctx context.Context) error {
	release, err := s.lock(ctx, 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	account, err := s.store.load(ctx)
	if err != nil {
		return err
	}
	if account.hasSession && account.configured {
		stepCtx, cancel := context.WithTimeout(ctx, loginTimeout)
		_ = s.dial(stepCtx, account, func(ctx context.Context, client *telegram.Client) error {
			_, err := client.API().AuthLogOut(ctx)
			return err
		})
		cancel()
	}
	return s.store.signedOut(ctx, "")
}

func (s *Service) activate(ctx context.Context, authorization *tg.AuthAuthorization) error {
	user, ok := authorization.User.(*tg.User)
	if !ok {
		return LoginError{"Telegram 没有返回账号信息"}
	}
	name := strings.TrimSpace(user.FirstName + " " + user.LastName)
	if user.Username != "" {
		name = strings.TrimSpace(name + " @" + user.Username)
	}
	return s.store.activate(ctx, user.ID, name)
}

// step runs one login step and keeps a readable reason on failure.
func (s *Service) step(ctx context.Context, account Account, fn func(context.Context, *telegram.Client) error) error {
	stepCtx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	err := s.dial(stepCtx, account, fn)
	if err == nil {
		return nil
	}
	message := describe(err)
	s.store.fail(ctx, message)
	var loginErr LoginError
	if errors.As(err, &loginErr) || isTelegramError(err) {
		return LoginError{message}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return LoginError{"连接 Telegram 超时，请检查服务器网络或代理后重试"}
	}
	return err
}

func isTelegramError(err error) bool {
	_, ok := tgerr.As(err)
	var signUp *auth.SignUpRequired
	return ok || errors.As(err, &signUp)
}

// describe turns a Telegram error into a reason an administrator can act on.
func describe(err error) string {
	var signUp *auth.SignUpRequired
	switch {
	case errors.As(err, &signUp), tgerr.Is(err, "PHONE_NUMBER_UNOCCUPIED"):
		return "该手机号尚未注册 Telegram"
	case tgerr.Is(err, "PHONE_CODE_INVALID", "PHONE_CODE_EMPTY"):
		return "验证码不正确"
	case tgerr.Is(err, "PHONE_CODE_EXPIRED"):
		return "验证码已过期，请重新获取"
	case tgerr.Is(err, "PASSWORD_HASH_INVALID"):
		return "两步验证密码不正确"
	case tgerr.Is(err, "PHONE_NUMBER_INVALID"):
		return "手机号不正确，请带国际区号，例如 +8613800000000"
	case tgerr.Is(err, "PHONE_NUMBER_BANNED"):
		return "该手机号已被 Telegram 封禁"
	case tgerr.Is(err, "API_ID_INVALID", "API_ID_PUBLISHED_FLOOD"):
		return "api_id 或 api_hash 无效"
	}
	if wait, ok := tgerr.AsFloodWait(err); ok {
		return fmt.Sprintf("请求过于频繁，Telegram 要求等待 %s 后再试", wait.Round(time.Second))
	}
	var loginErr LoginError
	if errors.As(err, &loginErr) {
		return loginErr.Message
	}
	return err.Error()
}
