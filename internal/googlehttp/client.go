package googlehttp

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Google API returned HTTP %d: %s", e.Status, e.Body)
}

func (e *APIError) HTTPStatus() (string, int) {
	return "Google API", e.Status
}

type TokenError struct {
	Status      int
	Body        string
	Code        string
	Description string
}

func (e *TokenError) Error() string {
	return fmt.Sprintf("Google token endpoint returned HTTP %d: %s", e.Status, e.Body)
}

func (e *TokenError) HTTPStatus() (string, int) {
	return "Google token endpoint", e.Status
}

type ServiceAccount struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

func AccessToken(serviceAccountKey, adminEmail string, scopes []string) (string, error) {
	if len(scopes) == 0 {
		return "", fmt.Errorf("Google API scopes are required")
	}
	var account ServiceAccount
	if err := json.Unmarshal([]byte(serviceAccountKey), &account); err != nil {
		return "", fmt.Errorf("decode Google service account key: %w", err)
	}
	if account.ClientEmail == "" || account.PrivateKey == "" {
		return "", fmt.Errorf("Google service account key is missing client_email or private_key")
	}
	if account.TokenURI == "" {
		account.TokenURI = "https://oauth2.googleapis.com/token"
	}
	block, _ := pem.Decode([]byte(account.PrivateKey))
	if block == nil {
		return "", fmt.Errorf("decode Google service account private key: invalid PEM")
	}
	privateKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if pkcs1Key, pkcs1Err := x509.ParsePKCS1PrivateKey(block.Bytes); pkcs1Err == nil {
			privateKey = pkcs1Key
		} else {
			return "", fmt.Errorf("parse Google service account private key: %w", err)
		}
	}
	rsaKey, ok := privateKey.(*rsa.PrivateKey)
	if !ok {
		return "", fmt.Errorf("Google service account private key is not RSA")
	}
	now := time.Now()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims := map[string]interface{}{
		"iss": account.ClientEmail, "scope": strings.Join(scopes, " "),
		"aud": account.TokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
	if adminEmail != "" {
		claims["sub"] = adminEmail
	}
	encodedClaims, _ := json.Marshal(claims)
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(encodedClaims)
	digest := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign Google service account token: %w", err)
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {unsigned + "." + base64.RawURLEncoding.EncodeToString(signature)}}
	request, err := http.NewRequest(http.MethodPost, account.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("create Google token request: %w", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// Token requests are side-effect free, so transient failures may be replayed.
	response, err := doWithRetry(&http.Client{Timeout: 15 * time.Second}, request, true)
	if err != nil {
		return "", fmt.Errorf("request Google access token: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		var oauthError struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &oauthError)
		return "", &TokenError{
			Status: response.StatusCode, Body: strings.TrimSpace(string(body)),
			Code: oauthError.Error, Description: oauthError.Description,
		}
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(response.Body).Decode(&token); err != nil || token.AccessToken == "" {
		return "", fmt.Errorf("Google token response did not contain an access token")
	}
	return token.AccessToken, nil
}

func Request(serviceAccountKey, adminEmail, method, endpoint string, payload, result interface{}, scopes []string) error {
	token, err := AccessToken(serviceAccountKey, adminEmail, scopes)
	if err != nil {
		return err
	}
	var body io.Reader
	if payload != nil {
		encoded, encodeErr := json.Marshal(payload)
		if encodeErr != nil {
			return fmt.Errorf("encode Google request: %w", encodeErr)
		}
		body = strings.NewReader(string(encoded))
	}
	request, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return fmt.Errorf("create Google request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := doWithRetry(&http.Client{Timeout: 15 * time.Second}, request, idempotent(method))
	if err != nil {
		return fmt.Errorf("call Google API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		details, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return &APIError{Status: response.StatusCode, Body: strings.TrimSpace(string(details))}
	}
	if result != nil && response.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(response.Body).Decode(result); err != nil {
			return fmt.Errorf("decode Google API response: %w", err)
		}
	}
	return nil
}
