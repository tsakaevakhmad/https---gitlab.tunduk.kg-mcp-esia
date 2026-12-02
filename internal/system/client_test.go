package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
)

// esia — поддельная ЕСИ: каждый /connect/token выдаёт новый токен tok-N; принимается только последний
// (как после отзыва старого токена).
type esia struct {
	issued atomic.Int32
	srv    *httptest.Server
}

func newESIA(t *testing.T) *esia {
	t.Helper()
	e := &esia{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /connect/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("client_secret") != "secret" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := e.issued.Add(1)
		_, _ = fmt.Fprintf(w, `{"access_token":"tok-%d","expires_in":3600}`, n)
	})
	mux.HandleFunc("GET /Grafana/api/v1/Clients/Count", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer tok-%d", e.issued.Load()) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"count":144}`)
	})
	mux.HandleFunc("GET /Grafana/api/v1/Users/ByRegistrationDate", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"interval must be one of: day, month, year"}`)
	})
	mux.HandleFunc("GET /Grafana/api/v1/Users/ByGender", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *esia) client(secret string) *Client {
	return New(&config.Config{
		ESIAURL: e.srv.URL, ESIAAPIPath: "/Grafana/api/v1", ESIATokenURL: e.srv.URL + "/connect/token",
		ESIAClientID: "mcp", ESIAClientSecret: secret, ESIAScope: "statistics_api IdentityServerApi",
		SystemTimeout: 5 * time.Second,
	})
}

func TestTokenCachedAndRefreshedOn401(t *testing.T) {
	e := newESIA(t)
	c := e.client("secret")
	ctx := context.Background()

	for range 3 {
		if n, err := c.ClientsCount(ctx, Period{From: "2026-01-01"}); err != nil || n != 144 {
			t.Fatalf("ClientsCount: %d, %v", n, err)
		}
	}
	if n := e.issued.Load(); n != 1 {
		t.Fatalf("токен должен кэшироваться: выдано %d", n)
	}

	// ЕСИ отозвала токен (выдали новый кому-то ещё) — клиент получает свежий и повторяет запрос.
	e.issued.Add(1)
	if n, err := c.ClientsCount(ctx, Period{}); err != nil || n != 144 {
		t.Fatalf("после 401: %d, %v", n, err)
	}
}

func TestTokenExpires(t *testing.T) {
	e := newESIA(t)
	c := e.client("secret")
	now := time.Now()
	c.tokens.now = func() time.Time { return now }
	if _, err := c.ClientsCount(context.Background(), Period{}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour - tokenSkew + time.Second) // истекает с запасом
	if _, err := c.ClientsCount(context.Background(), Period{}); err != nil {
		t.Fatal(err)
	}
	if n := e.issued.Load(); n != 2 {
		t.Fatalf("истёкший токен надо обновить: выдано %d", n)
	}
}

func TestErrors(t *testing.T) {
	e := newESIA(t)
	ctx := context.Background()

	if _, err := e.client("wrong").ClientsCount(ctx, Period{}); err == nil {
		t.Fatal("неверный секрет: ждали ошибку токена")
	}
	c := e.client("secret")
	if _, err := c.UsersByRegistrationDate(ctx, "week", Period{}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("400: ждали ErrBadRequest, получили %v", err)
	}
	if _, err := c.UsersByGender(ctx, Period{}); err == nil || errors.Is(err, ErrBadRequest) {
		t.Fatalf("403: ждали ошибку системы, получили %v", err)
	}
}
