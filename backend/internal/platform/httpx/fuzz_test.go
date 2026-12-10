package httpx

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// FuzzDecodeJSON: request bodies are attacker controlled. Decoding never
// panics and every failure is a client error with a stable code.
func FuzzDecodeJSON(f *testing.F) {
	f.Add([]byte(`{"email":"a@example.com","password":"x","totp_code":"123456"}`), "application/json")
	f.Add([]byte(`{"email":`), "application/json; charset=utf-8")
	f.Add([]byte(`{} {}`), "")
	f.Add([]byte(`[1,2,3]`), "text/plain")
	f.Fuzz(func(t *testing.T, body []byte, contentType string) {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", bytes.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		var dst struct {
			Email    string  `json:"email"`
			Password string  `json:"password"`
			TOTP     *string `json:"totp_code"`
			Client   string  `json:"client"`
		}
		err := DecodeJSON(httptest.NewRecorder(), req, &dst)
		if err == nil {
			return
		}
		var apiErr *Error
		if !errors.As(err, &apiErr) {
			t.Fatalf("non-API error %T: %v", err, err)
		}
		if apiErr.Status < 400 || apiErr.Status >= 500 || apiErr.Code == "" {
			t.Fatalf("decode failure must be a coded 4xx, got %d %q", apiErr.Status, apiErr.Code)
		}
	})
}
