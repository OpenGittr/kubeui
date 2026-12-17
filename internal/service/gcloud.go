package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// gkeScopes match what gke-gcloud-auth-plugin requests for its access tokens.
var gkeScopes = []string{
	"https://www.googleapis.com/auth/cloud-platform",
	"https://www.googleapis.com/auth/userinfo.email",
}

// gcloudConfigDir locates gcloud's config directory the same way gcloud does.
func gcloudConfigDir() string {
	if dir := os.Getenv("CLOUDSDK_CONFIG"); dir != "" {
		return dir
	}
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "gcloud")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gcloud")
}

// gcloudConfigAccount reads the active account straight from gcloud's config
// files. Same answer as `gcloud auth list --filter=status:ACTIVE`, without a
// 5-second subprocess — and it still works when the credentials themselves
// have expired, which is exactly when we need to know the account.
func gcloudConfigAccount() string {
	dir := gcloudConfigDir()
	if dir == "" {
		return ""
	}

	configName := "default"
	if data, err := os.ReadFile(filepath.Join(dir, "active_config")); err == nil {
		if name := strings.TrimSpace(string(data)); name != "" {
			configName = name
		}
	}

	return iniValue(filepath.Join(dir, "configurations", "config_"+configName), "account")
}

// iniValue pulls a single `key = value` out of a gcloud INI config file.
func iniValue(path, key string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		k, v, found := strings.Cut(line, "=")
		if !found || strings.TrimSpace(k) != key {
			continue
		}
		return strings.TrimSpace(v)
	}
	return ""
}

// gcloudCredentialFile returns the path to the credentials gcloud stored for
// an account, or "" when that account has never been logged in.
func gcloudCredentialFile(account string) string {
	dir := gcloudConfigDir()
	if dir == "" || account == "" {
		return ""
	}

	path := filepath.Join(dir, "legacy_credentials", account, "adc.json")
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// gcloudTokenSource builds an in-process OAuth token source from the refresh
// token gcloud already holds for an account. This is what lets kubeui skip
// gke-gcloud-auth-plugin entirely: the token source refreshes silently on
// expiry instead of a subprocess exiting 1 in the middle of a session.
//
// Falls back to Application Default Credentials when the account has no
// stored credential (e.g. only `gcloud auth application-default login` was run).
func gcloudTokenSource(ctx context.Context, account string) (oauth2.TokenSource, error) {
	if path := gcloudCredentialFile(account); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading gcloud credentials for %s: %w", account, err)
		}

		var stored gcloudUserCredential
		if err := json.Unmarshal(data, &stored); err == nil && stored.Type == "authorized_user" {
			return oauth2.ReuseTokenSource(nil, &gcloudUserTokenSource{
				ctx:      ctx,
				path:     path,
				tokenURL: google.Endpoint.TokenURL,
			}), nil
		}

		creds, err := google.CredentialsFromJSON(ctx, data, gkeScopes...)
		if err != nil {
			return nil, fmt.Errorf("parsing gcloud credentials for %s: %w", account, err)
		}
		return creds.TokenSource, nil
	}

	creds, err := google.FindDefaultCredentials(ctx, gkeScopes...)
	if err != nil {
		return nil, fmt.Errorf("no usable google credentials for %s: %w", account, err)
	}
	return creds.TokenSource, nil
}

// gcloudUserCredential is the part of gcloud's adc.json needed to refresh a
// user account's access token.
type gcloudUserCredential struct {
	Type         string `json:"type"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	RaptToken    string `json:"rapt_token"`
}

// gcloudUserTokenSource refreshes a gcloud user account's access token,
// including the reauth proof token (RAPT) that Google Workspace orgs with a
// session-length policy require. The oauth2 library drops that field, so its
// refreshes fail with invalid_rapt even while gcloud and kubectl work.
//
// The file is re-read on every refresh because gcloud rotates the RAPT on
// reauth, which can happen in a terminal while kubeui is running.
type gcloudUserTokenSource struct {
	ctx      context.Context
	path     string
	tokenURL string
}

func (s *gcloudUserTokenSource) Token() (*oauth2.Token, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, fmt.Errorf("no credentials: reading gcloud credentials: %w", err)
	}
	var cred gcloudUserCredential
	if err := json.Unmarshal(data, &cred); err != nil {
		return nil, fmt.Errorf("parsing gcloud credentials: %w", err)
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {cred.ClientID},
		"client_secret": {cred.ClientSecret},
		"refresh_token": {cred.RefreshToken},
	}
	if cred.RaptToken != "" {
		form.Set("rapt", cred.RaptToken)
	}

	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("refreshing google token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("refreshing google token: %w", err)
	}

	var result struct {
		AccessToken      string `json:"access_token"`
		TokenType        string `json:"token_type"`
		ExpiresIn        int64  `json:"expires_in"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		ErrorURI         string `json:"error_uri"`
	}
	parseErr := json.Unmarshal(body, &result)

	if resp.StatusCode != http.StatusOK {
		return nil, &oauth2.RetrieveError{
			Response:         resp,
			Body:             body,
			ErrorCode:        result.Error,
			ErrorDescription: result.ErrorDescription,
			ErrorURI:         result.ErrorURI,
		}
	}
	if parseErr != nil {
		return nil, fmt.Errorf("parsing google token response: %w", parseErr)
	}
	if result.AccessToken == "" {
		return nil, fmt.Errorf("google token response has no access_token")
	}

	return &oauth2.Token{
		AccessToken: result.AccessToken,
		TokenType:   result.TokenType,
		Expiry:      time.Now().Add(time.Duration(result.ExpiresIn) * time.Second),
	}, nil
}
