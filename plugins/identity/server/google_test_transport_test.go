package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/googlehttp"
)

type googleTestTransport func(*http.Request) (*http.Response, error)

func (transport googleTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func setupGoogleTestTransport(t *testing.T, handler func(*http.Request) (int, string)) string {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	account, err := json.Marshal(googlehttp.ServiceAccount{ClientEmail: "service@example.com", PrivateKey: string(key), TokenURI: "https://oauth2.googleapis.com/token"})
	if err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	http.DefaultTransport = googleTestTransport(func(request *http.Request) (*http.Response, error) {
		status, body := handler(request)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: request}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	return string(account)
}
