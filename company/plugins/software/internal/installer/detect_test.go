package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"software/internal/catalog"
	"software/internal/store"
	"software/internal/verify"
)

type detectRunner struct{ installed string }

func (r detectRunner) Run(_ context.Context, c verify.Cmd) (string, error) {
	switch {
	case c.Name == "dpkg-query" && c.Args[len(c.Args)-1] == r.installed:
		return "installed 4.98.0-1", nil
	case c.Name == "dpkg" && filepath.Base(c.Args[1]) == "packed":
		return "desk:amd64: " + c.Args[1] + "\n", nil
	case c.Name == "flatpak":
		return "com.other.App\t1.0\ncom.getpostman.Postman\t12.40.4\n", nil
	case c.Name == "snap":
		return "Name     Version  Rev\n" + c.Args[1] + "  9.12.0   57\n", nil
	case c.Name == "defaults":
		return "7.0\n", nil
	case c.Name == "bash":
		// The real bash, over a script that only works when loaded as nvm is.
		return verify.ExecRunner{}.Run(context.Background(), c)
	case filepath.Base(c.Name) == "jq" && c.Args[0] == "--version":
		return "jq-1.7\n", nil
	}
	return "", errors.New("no packages found")
}

func TestFoundOutside(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	touch := func(rel string) string {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	jq, postman := touch("sys/jq"), touch("sys/postman")
	touch("Applications/Tool.app/x")
	if err := os.Symlink(touch("usr/packed"), filepath.Join(home, "sys/tool")); err != nil {
		t.Fatal(err)
	}
	nvm := touch(".nvm/nvm.sh")
	script := "echo noise\n[ \"$1\" = --no-use ] && nvm() { [ \"$NVM_DIR/nvm.sh\" = '" + nvm + "' ] && [ \"$1\" = --version ] && echo 0.41.0; }\n"
	if err := os.WriteFile(nvm, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(touch("opt/own/1/own"), filepath.Join(home, "sys/own")); err != nil {
		t.Fatal(err)
	}

	const linux, mac = catalog.Platform("linux/amd64"), catalog.Platform("darwin/arm64")
	entry := func(name, kind string, p catalog.Platform, a catalog.Artifact) catalog.Software {
		v := catalog.Version{Source: "url", Artifacts: map[catalog.Platform]catalog.Artifact{p: a}}
		if a.Init != "" {
			v.Env = map[string]string{"NVM_DIR": "~/.nvm"}
		}
		return catalog.Software{Name: name, Kind: kind, Versions: map[string]catalog.Version{"1": v}}
	}
	verified := func(sw catalog.Software, bin string) catalog.Software {
		v := sw.Versions["1"]
		v.Verify = &catalog.Verify{Type: "command", Bin: bin}
		sw.Versions["1"] = v
		return sw
	}
	editor := entry("editor", "app", linux, catalog.Artifact{Format: "deb", Bin: []string{"x/jq"}})
	editor.VersionCommand = []string{"jq", "--version"}
	shell := entry("nvm", "cli", linux, catalog.Artifact{Format: "tar.gz", Init: "nvm-1/nvm.sh"})
	shell.VersionCommand = []string{"nvm", "--version"}
	packed := entry("postman", "app", linux, catalog.Artifact{Bin: []string{"app/Postman"}})
	packed.Flatpak = "com.getpostman.Postman"
	absent := entry("gone", "app", linux, catalog.Artifact{Bin: []string{"gone"}})
	absent.Flatpak = "org.example.Gone"
	for _, tt := range []struct {
		name string
		plat catalog.Platform
		sw   catalog.Software
		want Outside
	}{
		{"command", linux, verified(entry("jq", "cli", linux, catalog.Artifact{Bin: []string{"x/jq"}}), "jq"), Outside{jq, "1.7"}},
		{"version command", linux, editor, Outside{jq, "1.7"}},
		{"package behind a command", linux, entry("tool", "app", linux, catalog.Artifact{Format: "deb", Bin: []string{"opt/tool"}}), Outside{"package desk", "4.98.0-1"}},
		{"another product in lowercase", linux, entry("postman", "app", linux, catalog.Artifact{Bin: []string{"app/Postman"}}), Outside{}},
		{"no command declared", linux, entry("postman", "app", linux, catalog.Artifact{}), Outside{Where: postman}},
		{"absent", linux, entry("uv", "cli", linux, catalog.Artifact{Bin: []string{"uv"}}), Outside{}},
		{"own leftover link", linux, entry("own", "cli", linux, catalog.Artifact{Bin: []string{"own"}}), Outside{}},
		{"package", linux, entry("desk", "app", linux, catalog.Artifact{Format: "deb", Scope: "system"}), Outside{"package desk", "4.98.0-1"}},
		{"package named by the file", linux, entry("other", "cli", linux, catalog.Artifact{URL: "https://example.com/+files/desk_1.0+ds-2_amd64.deb", Format: "deb", Scope: "system"}), Outside{"package desk", "4.98.0-1"}},
		{"file not named as Debian does", linux, entry("desk", "app", linux, catalog.Artifact{URL: "https://example.com/other-amd64.deb", Format: "deb", Scope: "system"}), Outside{"package desk", "4.98.0-1"}},
		{"no package", linux, entry("other", "app", linux, catalog.Artifact{Format: "deb", Scope: "system"}), Outside{}},
		{"app", mac, entry("tool", "app", mac, catalog.Artifact{Format: "dmg", App: "Tool"}), Outside{filepath.Join(home, "Applications/Tool.app"), "7.0"}},
		{"no app", mac, entry("gone", "app", mac, catalog.Artifact{Format: "dmg", App: "Surely Not Installed"}), Outside{}},
		{"flatpak", linux, packed, Outside{"flatpak com.getpostman.Postman", "12.40.4"}},
		{"no flatpak", linux, absent, Outside{}},
		{"shell version", linux, shell, Outside{nvm, "0.41.0"}},
		{"shell", linux, entry("nvm", "cli", linux, catalog.Artifact{Format: "tar.gz", Init: "nvm-1/nvm.sh"}), Outside{Where: nvm}},
	} {
		s := &Service{
			Platform: tt.plat, Runner: detectRunner{installed: "desk"},
			Layout: store.Layout{Opt: filepath.Join(home, "opt"), Apps: filepath.Join(home, "Applications")},
			LookPath: func(n string) (string, error) {
				p := filepath.Join(home, "sys", n)
				_, err := os.Stat(p)
				return p, err
			},
		}
		getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
		if got := s.FoundOutside(context.Background(), tt.sw, "1", getenv); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestSnapVersion(t *testing.T) {
	t.Parallel()
	s := &Service{Runner: detectRunner{}}
	for _, command := range []string{"mockoon", "mockoon.cli"} {
		if got := s.snapVersion(context.Background(), command); got != "9.12.0" {
			t.Errorf("%s: got %q", command, got)
		}
	}
}
