package git

import "testing"

func TestReplaceHostInText(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		alias    string
		wantURL  string
		wantFull string
	}{
		{
			name:     "ssh with port",
			input:    "git@github.com:22/group/project.git",
			alias:    "github-work",
			wantURL:  "git@github-work:22/group/project.git",
			wantFull: "git@github-work:22/group/project.git",
		},
		{
			name:     "ssh plain",
			input:    "git@github.com:group/project.git",
			alias:    "github-work",
			wantURL:  "git@github-work:group/project.git",
			wantFull: "git@github-work:group/project.git",
		},
		{
			name:     "https",
			input:    "https://github.com/group/project.git",
			alias:    "github-work",
			wantURL:  "git@github-work:group/project.git",
			wantFull: "git@github-work:group/project.git",
		},
		{
			name:     "full command",
			input:    "git remote add origin https://github.com/group/project.git",
			alias:    "github-work",
			wantURL:  "git@github-work:group/project.git",
			wantFull: "git remote add origin git@github-work:group/project.git",
		},
		{
			name:    "no url",
			input:   "just some text",
			alias:   "github-work",
			wantURL: "",
		},
	}
	for _, tc := range cases {
		url, full := ReplaceHostInText(tc.input, tc.alias)
		if url != tc.wantURL || full != tc.wantFull {
			t.Fatalf("%s: got %q / %q, want %q / %q", tc.name, url, full, tc.wantURL, tc.wantFull)
		}
	}
}

func TestGitRemoteCommand(t *testing.T) {
	if got := GitRemoteCommand("git@github:group/project.git"); got != "git remote add origin git@github:group/project.git" {
		t.Fatalf("command = %q", got)
	}
	if got := GitRemoteCommand(""); got != "" {
		t.Fatalf("empty url should give an empty command, got %q", got)
	}
}

func TestTemplatesAreConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, tpl := range quickKeyTemplates() {
		if seen[tpl.Name] {
			t.Fatalf("duplicate key template name %q", tpl.Name)
		}
		seen[tpl.Name] = true
		if tpl.TitleKey == "" {
			t.Fatalf("template %q has no title key", tpl.ID)
		}
	}
	for _, tpl := range quickHostTemplates() {
		if _, ok := keyTemplateByID(tpl.KeyID); !ok {
			t.Fatalf("host template %q references unknown key %q", tpl.ID, tpl.KeyID)
		}
	}
}
