package googlehttp

import (
	"strings"
	"testing"
)

func TestAccessTokenRequiresExplicitScopes(t *testing.T) {
	if _, err := AccessToken("{}", "admin@example.org", nil); err == nil || !strings.Contains(err.Error(), "scopes") {
		t.Fatalf("missing scopes: %v", err)
	}
}
