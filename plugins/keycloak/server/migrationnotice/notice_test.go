package migrationnotice

import (
	"testing"
)

func TestRenderKeycloakMigrationText(t *testing.T) {
	got := Render(
		"Hi @{{username}}, account {{account}}, password {{password}}. {{login_instructions}}",
		"alice",
		"alice@fysiksektionen.se",
		"temporary-password",
		"create-kth",
		true,
	)
	wantInstructions := LoginInstructions("create-kth", true, "alice@fysiksektionen.se")
	if got != "Hi @alice, account alice@fysiksektionen.se, password temporary-password. "+wantInstructions {
		t.Fatalf("rendered migration text = %q", got)
	}
	got = Render("Custom {{account}}", "alice", "alice@fysiksektionen.se", "", "create-kth", false)
	if got != "Custom alice@fysiksektionen.se"+LoginInstructions("create-kth", false, "alice@fysiksektionen.se") {
		t.Fatalf("rendered custom migration text = %q", got)
	}
	got = Render("Legacy {{login_method}}", "alice", "alice@fysiksektionen.se", "", "create-external", false)
	if got != "Legacy {{login_method}}" {
		t.Fatalf("rendered legacy migration placeholder = %q", got)
	}
}

func TestKeycloakMigrationLoginInstructions(t *testing.T) {
	for _, tt := range []struct {
		name, method, want string
		keepSAML           bool
	}{
		{
			name:   "external account uses KTH button",
			method: "create-external",
			want:   "To sign in to Mattermost, first log-in to student@example.org at accounts.google.com with your temporary password, then use the KTH button in Mattermost with your @fysiksektionen.se account.",
		},
		{
			name:   "KTH account uses KTH button",
			method: "create-kth",
			want:   "To sign in to Mattermost, select the KTH button and sign in with your KTH account.",
		},
		{
			name:     "SAML remains available after migration",
			method:   "create-external",
			keepSAML: true,
			want:     "Although a Google account has been created for you, you should continue signing in to Mattermost through the 'International Student' sign-in.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := LoginInstructions(tt.method, tt.keepSAML, "student@example.org"); got != tt.want {
				t.Fatalf("login instructions = %q, want %q", got, tt.want)
			}
		})
	}
}
