package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Error struct {
	Status int
	Detail string
}

func (e Error) Error() string { return e.Detail }

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if value != nil {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func Detail(w http.ResponseWriter, status int, detail string) {
	JSON(w, status, map[string]any{"detail": detail})
}

func DecodeJSON(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return Error{Status: http.StatusUnprocessableEntity, Detail: "Invalid request body"}
	}
	return nil
}

type Middleware struct {
	Origin       string
	Requests     atomic.Uint64
	Errors       atomic.Uint64
	TotalLatency atomic.Uint64
}

type requestIDKey struct{}

func (m *Middleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			m.cors(w)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		m.cors(w)
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = randomID()
		}
		w.Header().Set("X-Request-ID", requestID)
		started := time.Now()
		wrapped := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if recovered := recover(); recovered != nil {
				m.Errors.Add(1)
				slog.Error("http panic", "request_id", requestID, "panic", recovered, "stack", string(debug.Stack()))
				if !wrapped.wroteHeader {
					Detail(wrapped, http.StatusInternalServerError, "Internal server error")
				}
			}
			duration := time.Since(started)
			m.Requests.Add(1)
			m.TotalLatency.Add(uint64(duration))
			if wrapped.status >= 500 {
				m.Errors.Add(1)
			}
			slog.Info("http request", "request_id", requestID, "method", r.Method, "path", r.URL.Path, "status", wrapped.status, "duration", duration)
		}()
		next.ServeHTTP(wrapped, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, requestID)))
	})
}

func (m *Middleware) Metrics(w http.ResponseWriter, _ *http.Request) {
	requests := m.Requests.Load()
	latency := m.TotalLatency.Load()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte("# TYPE nmverify_http_requests_total counter\n"))
	_, _ = w.Write([]byte("nmverify_http_requests_total " + strconv.FormatUint(requests, 10) + "\n"))
	_, _ = w.Write([]byte("# TYPE nmverify_http_errors_total counter\n"))
	_, _ = w.Write([]byte("nmverify_http_errors_total " + strconv.FormatUint(m.Errors.Load(), 10) + "\n"))
	_, _ = w.Write([]byte("# TYPE nmverify_http_latency_seconds_total counter\n"))
	_, _ = w.Write([]byte("nmverify_http_latency_seconds_total " + strconv.FormatFloat(float64(latency)/float64(time.Second), 'f', 6, 64) + "\n"))
}

func (m *Middleware) cors(w http.ResponseWriter) {
	if m.Origin == "" {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", m.Origin)
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
}

type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func RequestID(ctx context.Context) string {
	value, _ := ctx.Value(requestIDKey{}).(string)
	return value
}

func randomID() string {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		return strings.ReplaceAll(time.Now().UTC().Format(time.RFC3339Nano), ":", "")
	}
	return hex.EncodeToString(buffer)
}
