package mutagen

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// DefaultIgnores are appended to every flok-managed sync session.
// Mutagen's own VCS-ignore mode handles .git, but these cover the noisy
// build/cache directories that show up in most projects.
var DefaultIgnores = []string{
	"node_modules",
	".venv",
	"venv",
	"__pycache__",
	"dist",
	"build",
	"target",
	".DS_Store",
	".idea",
	".vscode",
}

// Create starts a new bidirectional sync session.
// alpha and beta are Mutagen endpoint strings (local path or user@host:path).
func Create(name, alpha, beta string, extraIgnores []string) error {
	args := []string{
		"sync", "create",
		"--name", name,
		"--ignore-vcs",
		"--sync-mode", "two-way-resolved",
	}
	for _, ig := range append(append([]string{}, DefaultIgnores...), extraIgnores...) {
		args = append(args, "--ignore", ig)
	}
	args = append(args, alpha, beta)
	return run(args...)
}

// Terminate stops and removes a sync session by name. Missing sessions are not an error.
func Terminate(name string) error {
	// Check whether the session exists; mutagen errors out hard otherwise.
	exists, err := Exists(name)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	return run("sync", "terminate", name)
}

// Pause pauses a session.
func Pause(name string) error { return run("sync", "pause", name) }

// Resume resumes a paused session.
func Resume(name string) error { return run("sync", "resume", name) }

// Exists reports whether a session with the given name exists.
func Exists(name string) (bool, error) {
	out, err := output("sync", "list")
	if err != nil {
		return false, err
	}
	// `mutagen sync list` prints sessions in a multi-line block per session
	// with a "Name: <n>" field. Match it line-anchored to avoid false positives.
	needle := "Name: " + name
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == needle {
			return true, nil
		}
	}
	return false, nil
}

// Session is a minimal view of a Mutagen sync session.
type Session struct {
	Name   string
	Alpha  string
	Beta   string
	Status string
}

// List returns sessions whose names start with "flok-".
func List() ([]Session, error) {
	out, err := output("sync", "list")
	if err != nil {
		return nil, err
	}
	return parseList(out), nil
}

func parseList(out string) []Session {
	var sessions []Session
	var cur *Session
	flush := func() {
		if cur != nil && strings.HasPrefix(cur.Name, "flok-") {
			sessions = append(sessions, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(out, "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trim, "Name:"):
			flush()
			cur = &Session{Name: strings.TrimSpace(strings.TrimPrefix(trim, "Name:"))}
		case cur != nil && strings.HasPrefix(trim, "URL:"):
			url := strings.TrimSpace(strings.TrimPrefix(trim, "URL:"))
			if cur.Alpha == "" {
				cur.Alpha = url
			} else if cur.Beta == "" {
				cur.Beta = url
			}
		case cur != nil && strings.HasPrefix(trim, "Status:"):
			cur.Status = strings.TrimSpace(strings.TrimPrefix(trim, "Status:"))
		}
	}
	flush()
	return sessions
}

func run(args ...string) error {
	cmd := exec.Command("mutagen", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mutagen %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func output(args ...string) (string, error) {
	cmd := exec.Command("mutagen", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("mutagen %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
