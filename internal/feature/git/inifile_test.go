package git

import (
	"reflect"
	"testing"
)

func TestParseIniSectionsAndValues(t *testing.T) {
	raw := `# global
[user]
	name = Ada
	email = ada@example.com
[core]
	autocrlf = input
[includeIf "gitdir:~/work/"]
	path = ~/.gitconfig-work
[credential]
	helper = manager
	helper = store
`
	ini := parseIni(raw)
	if got, _ := ini.Last("user", "name"); got != "Ada" {
		t.Fatalf("user.name = %q", got)
	}
	if got, _ := ini.Last("core", "autocrlf"); got != "input" {
		t.Fatalf("core.autocrlf = %q", got)
	}
	if got := ini.Values("credential", "helper"); !reflect.DeepEqual(got, []string{"manager", "store"}) {
		t.Fatalf("credential.helper = %#v", got)
	}
	values := ini.mapValues()
	if values["credential.helper"] != "store" {
		t.Fatalf("mapValues last wins: %q", values["credential.helper"])
	}
	if values["includeif.gitdir:~/work/.path"] != "~/.gitconfig-work" {
		t.Fatalf("includeIf map key missing: %#v", values)
	}
}

func TestParseIniCRLF(t *testing.T) {
	ini := parseIni("[user]\r\n\tname = Ada\r\n")
	if ini.EOL != "\r\n" {
		t.Fatalf("EOL = %q", ini.EOL)
	}
	if got, _ := ini.Last("user", "name"); got != "Ada" {
		t.Fatalf("name = %q", got)
	}
}

func TestDiffForm(t *testing.T) {
	values := map[string]string{
		"user.name":      "Old",
		"core.quotepath": "true",
	}
	form := formFromValues(values)
	form.UserName = "New"
	form.QuotePath = false
	changes := diffForm(values, form)
	if len(changes) != 2 {
		t.Fatalf("changes = %+v", changes)
	}
	if changes[0] != (keyChange{Key: "user.name", Old: "Old", New: "New"}) {
		t.Fatalf("first change = %+v", changes[0])
	}
	if changes[1].Key != "core.quotepath" || changes[1].New != "false" {
		t.Fatalf("quotepath change = %+v", changes[1])
	}
}

func TestDiffFormDefaultsQuotePath(t *testing.T) {
	form := formFromValues(map[string]string{})
	if !form.QuotePath {
		t.Fatal("core.quotepath defaults to true")
	}
	if changes := diffForm(map[string]string{}, form); len(changes) != 0 {
		t.Fatalf("defaults should produce no changes: %+v", changes)
	}
}
