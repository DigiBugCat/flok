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

// listTemplate is a pipe-delimited per-session template. The order of fields
// here is the public contract between Mutagen and our parser.
// Fields: name | status | alpha-spec | beta-spec
// where each spec is "<protocol>|<user>|<host>|<path>".
const listTemplate = `{{range .}}{{.Name}}|{{.Status}}|{{.Alpha.Protocol}}|{{.Alpha.User}}|{{.Alpha.Host}}|{{.Alpha.Path}}|{{.Beta.Protocol}}|{{.Beta.User}}|{{.Beta.Host}}|{{.Beta.Path}}` + "\n" + `{{end}}`

// Session is a minimal view of a Mutagen sync session.
type Session struct {
	Name   string
	Status string
	Alpha  Endpoint
	Beta   Endpoint
}

// Endpoint describes one side of a sync session.
type Endpoint struct {
	Protocol string // "Local", "SSH", etc.
	User     string
	Host     string
	Path     string
}

// Display returns a human-readable form (path for local, user@host:path for SSH).
func (e Endpoint) Display() string {
	if e.Host == "" {
		return e.Path
	}
	if e.User != "" {
		return fmt.Sprintf("%s@%s:%s", e.User, e.Host, e.Path)
	}
	return fmt.Sprintf("%s:%s", e.Host, e.Path)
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
	sessions, err := all()
	if err != nil {
		return false, err
	}
	for _, s := range sessions {
		if s.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// List returns sessions whose names start with "flok-".
func List() ([]Session, error) {
	sessions, err := all()
	if err != nil {
		return nil, err
	}
	var out []Session
	for _, s := range sessions {
		if strings.HasPrefix(s.Name, "flok-") {
			out = append(out, s)
		}
	}
	return out, nil
}

// all returns every session known to the local mutagen daemon.
func all() ([]Session, error) {
	out, err := output("sync", "list", "--template", listTemplate)
	if err != nil {
		return nil, err
	}
	var sessions []Session
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "|")
		if len(fields) < 10 {
			continue
		}
		sessions = append(sessions, Session{
			Name:   fields[0],
			Status: fields[1],
			Alpha:  Endpoint{Protocol: fields[2], User: fields[3], Host: fields[4], Path: fields[5]},
			Beta:   Endpoint{Protocol: fields[6], User: fields[7], Host: fields[8], Path: fields[9]},
		})
	}
	return sessions, nil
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
