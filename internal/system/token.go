package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// tokenSkew — за сколько до истечения токен считается просроченным: запрос не должен уйти
// с токеном, который истечёт по дороге.
const tokenSkew = 60 * time.Second

// tokenSource получает токен ЕСИ (OAuth 2.0 client_credentials) и держит его до истечения.
// Один токен на все запросы: платформа делает несколько вызовов на вопрос, ходить за токеном
// каждый раз незачем.
type tokenSource struct {
	http             *http.Client
	url              string
	clientID, secret string
	scope            string
	now              func() time.Time

	mu      sync.Mutex
	access  string
	expires time.Time
}

func newTokenSource(hc *http.Client, tokenURL, clientID, secret, scope string) *tokenSource {
	return &tokenSource{http: hc, url: tokenURL, clientID: clientID, secret: secret, scope: scope, now: time.Now}
}

// token отдаёт действующий токен, при необходимости получая новый.
func (s *tokenSource) token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access != "" && s.now().Before(s.expires) {
		return s.access, nil
	}
	access, ttl, err := s.fetch(ctx)
	if err != nil {
		return "", err
	}
	s.access = access
	s.expires = s.now().Add(max(ttl-tokenSkew, 0))
	return access, nil
}

// reset забывает токен: следующий запрос получит новый.
func (s *tokenSource) reset() {
	s.mu.Lock()
	s.access = ""
	s.mu.Unlock()
}

func (s *tokenSource) fetch(ctx context.Context) (string, time.Duration, error) {
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {s.clientID},
		"client_secret": {s.secret},
		"scope":         {s.scope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := s.http.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("токен ЕСИ: сервер недоступен: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// Тело не возвращаем и не логируем: там может быть эхо параметров клиента.
		return "", 0, fmt.Errorf("токен ЕСИ: ответ %d (проверьте ESIA_CLIENT_ID, ESIA_CLIENT_SECRET, ESIA_SCOPE)", resp.StatusCode)
	}
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", 0, fmt.Errorf("токен ЕСИ: разбор ответа: %w", err)
	}
	if body.AccessToken == "" {
		return "", 0, errors.New("токен ЕСИ: в ответе нет access_token")
	}
	ttl := time.Duration(body.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return body.AccessToken, ttl, nil
}
