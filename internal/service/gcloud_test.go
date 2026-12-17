package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestGcloudUserTokenSourceRapt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "refresh" ||
			r.FormValue("rapt") != "fresh" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"reauth related error (invalid_rapt)"}`)
			return
		}
		fmt.Fprint(w, `{"access_token":"access","expires_in":3599,"token_type":"Bearer"}`)
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "adc.json")
	write := func(rapt string) {
		t.Helper()
		data := fmt.Sprintf(`{"type":"authorized_user","client_id":"id","client_secret":"secret","refresh_token":"refresh","rapt_token":%q}`, rapt)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ts := &gcloudUserTokenSource{ctx: context.Background(), path: path, tokenURL: srv.URL}

	for _, rapt := range []string{"", "stale"} {
		write(rapt)
		if _, err := ts.Token(); !IsAuthError(err) {
			t.Fatalf("rapt %q: want an auth error, got %v", rapt, err)
		}
	}

	// Reauth in a terminal rewrites the file; the same source must pick it up.
	write("fresh")
	tok, err := ts.Token()
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "access" || !tok.Valid() {
		t.Fatalf("unexpected token: %+v", tok)
	}
}
