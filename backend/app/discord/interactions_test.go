package discord

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func signedRequest(t *testing.T, priv ed25519.PrivateKey, ts time.Time, body string) *http.Request {
	t.Helper()
	stamp := strconv.FormatInt(ts.Unix(), 10)
	sig := ed25519.Sign(priv, []byte(stamp+body))
	req := httptest.NewRequest(http.MethodPost, "/api/interactions", strings.NewReader(body))
	req.Header.Set("X-Signature-Ed25519", hex.EncodeToString(sig))
	req.Header.Set("X-Signature-Timestamp", stamp)
	return req
}

func TestVerifyRequest(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(pub)
	const body = `{"type":1}`

	t.Run("fresh valid signature", func(t *testing.T) {
		req := signedRequest(t, priv, time.Now(), body)
		if err := VerifyRequest(req, []byte(body), pubHex); err != nil {
			t.Fatalf("expected success, got %v", err)
		}
	})

	t.Run("tampered body", func(t *testing.T) {
		req := signedRequest(t, priv, time.Now(), body)
		if err := VerifyRequest(req, []byte(`{"type":2}`), pubHex); err == nil {
			t.Fatal("expected failure for a body that was not signed")
		}
	})

	t.Run("stale timestamp", func(t *testing.T) {
		req := signedRequest(t, priv, time.Now().Add(-10*time.Minute), body)
		if err := VerifyRequest(req, []byte(body), pubHex); err == nil {
			t.Fatal("expected a correctly signed but stale request to be rejected")
		}
	})

	t.Run("future timestamp", func(t *testing.T) {
		req := signedRequest(t, priv, time.Now().Add(10*time.Minute), body)
		if err := VerifyRequest(req, []byte(body), pubHex); err == nil {
			t.Fatal("expected a far-future timestamp to be rejected")
		}
	})

	t.Run("wrong-length public key does not panic", func(t *testing.T) {
		req := signedRequest(t, priv, time.Now(), body)
		if err := VerifyRequest(req, []byte(body), "abcd"); err == nil {
			t.Fatal("expected an error for a short public key")
		}
	})

	t.Run("missing headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/interactions", strings.NewReader(body))
		if err := VerifyRequest(req, []byte(body), pubHex); err == nil {
			t.Fatal("expected an error without signature headers")
		}
	})
}
