package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestConfigureLocalCA(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	caPath := filepath.Join(t.TempDir(), "local-ca.pem")
	certificatePEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: server.Certificate().Raw,
	})
	if err := os.WriteFile(caPath, certificatePEM, 0600); err != nil {
		t.Fatal(err)
	}

	client := model.NewAPIv4Client(server.URL)
	if err := configureLocalCA(client, server.URL, caPath); err != nil {
		t.Fatal(err)
	}

	response, err := client.HTTPClient.Get(server.URL)
	if err != nil {
		t.Fatalf("request with configured CA failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected response status: %s", response.Status)
	}
}

func TestConfigureLocalCARejectsNonLocalURL(t *testing.T) {
	caPath := filepath.Join(t.TempDir(), "local-ca.pem")
	if err := os.WriteFile(caPath, []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}

	err := configureLocalCA(model.NewAPIv4Client("https://mattermost.example.com"), "https://mattermost.example.com", caPath)
	if err == nil {
		t.Fatal("expected a non-local URL to be rejected")
	}
}
