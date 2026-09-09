package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthAllowsEmbeddedSession(t *testing.T) {
	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	req := httptest.NewRequest(http.MethodPost, "http://example.com:17808/api/status", nil)
	req.AddCookie(&http.Cookie{Name: embeddedSessionCookie, Value: "1"})
	rec := httptest.NewRecorder()
	Auth(next).ServeHTTP(rec, req)
	if !reached {
		t.Fatal("expected embedded session to reach the API handler")
	}
}

func TestAuthAllowsEmbeddedReferer(t *testing.T) {
	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	req := httptest.NewRequest(http.MethodPost, "http://example.com:17808/api/status", nil)
	req.Header.Set("Referer", "http://example.com:17808/?embedded=1")
	rec := httptest.NewRecorder()
	Auth(next).ServeHTTP(rec, req)
	if !reached {
		t.Fatal("expected embedded referer to reach the API handler")
	}
}

func TestAuthStillRequiresTokenWithoutEmbeddedSession(t *testing.T) {
	reached := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })
	req := httptest.NewRequest(http.MethodPost, "/api/status", nil)
	rec := httptest.NewRecorder()
	Auth(next).ServeHTTP(rec, req)
	if reached {
		t.Fatal("expected unauthenticated API request to be rejected")
	}
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("expected JSON auth response, got status=%d body=%q", rec.Code, rec.Body.String())
	}
}
