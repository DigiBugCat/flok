package hub

import "testing"

func TestRemoteSyncPath(t *testing.T) {
	cases := map[string]string{
		"~/Obsidian/Cassandra-Finance/.codex": "Obsidian/Cassandra-Finance/.codex",
		"~/dev/foo":                           "dev/foo",
		"~":                                   ".",
		"/etc/hosts":                          "/etc/hosts",
	}
	for in, want := range cases {
		if got := RemoteSyncPath(in); got != want {
			t.Errorf("RemoteSyncPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShellQuoteEscapesSingleQuotes(t *testing.T) {
	cases := map[string]string{
		"plain":       `'plain'`,
		"a b":         `'a b'`,
		"it's":        `'it'\''s'`,
		"$(rm -rf ~)": `'$(rm -rf ~)'`,
		";reboot":     `';reboot'`,
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidatePathRejectsControlChars(t *testing.T) {
	ok := []string{"~/Obsidian/Cassandra-Finance/.codex", "~/dev/foo", "/abs/path", "~/a b/c", "~"}
	for _, p := range ok {
		if err := ValidatePath(p); err != nil {
			t.Errorf("ValidatePath(%q) = %v, want nil", p, err)
		}
	}
	// Newline (heredoc-injection vector), tab (record delimiter), NUL, DEL.
	bad := []string{"~/a\nFLOK_EOF\ntouch /tmp/pwned\nb", "~/a\tb", "~/a\x00b", "~/a\x7fb", "~/a\rb"}
	for _, p := range bad {
		if err := ValidatePath(p); err == nil {
			t.Errorf("ValidatePath(%q) = nil, want error", p)
		}
	}
}

func TestRemoteShellPathQuotesUserPortion(t *testing.T) {
	cases := map[string]string{
		"~/dev/foo": `"$HOME"/'dev/foo'`,
		"~":         `"$HOME"`,
		"/abs/path": `'/abs/path'`,
		// A malicious-looking tilde path stays fully contained in single quotes.
		"~/a; rm -rf ~": `"$HOME"/'a; rm -rf ~'`,
		"~/x'y":         `"$HOME"/'x'\''y'`,
	}
	for in, want := range cases {
		if got := remoteShellPath(in); got != want {
			t.Errorf("remoteShellPath(%q) = %q, want %q", in, got, want)
		}
	}
}
