package hub

import (
	"bufio"
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/DigiBugCat/flok/internal/paths"
)

// Hub represents the remote canonical host accessed over SSH.
// All state on the hub lives under ~/.flok/.
type Hub struct {
	Addr string // user@host
}

func New(addr string) *Hub { return &Hub{Addr: addr} }

var safeName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

// ValidateBundleName rejects names that aren't safe to interpolate into shell
// commands or use as filesystem path components.
func ValidateBundleName(name string) error {
	if !safeName.MatchString(name) {
		return fmt.Errorf("invalid bundle name %q (allowed: letters, digits, _ . -; max 64 chars)", name)
	}
	return nil
}

// ssh runs a remote command and returns stdout. Stderr is included in the
// returned error message on failure.
func (h *Hub) ssh(remoteCmd string) (string, error) {
	cmd := exec.Command("ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", h.Addr, remoteCmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ssh %s: %w: %s", h.Addr, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// Ping verifies connectivity and that the remote shell is usable.
func (h *Hub) Ping() error {
	out, err := h.ssh("echo flok-ok")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "flok-ok" {
		return fmt.Errorf("unexpected response from %s: %q", h.Addr, out)
	}
	return nil
}

// Hostname returns the remote machine's `hostname` output. Used as the
// friendly display name for the hub.
func (h *Hub) Hostname() (string, error) {
	out, err := h.ssh("hostname")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// DisplayName formats a hub for human display. If name is non-empty and
// differs from the host portion of addr, returns "name (host)"; otherwise
// just the host portion of addr.
func DisplayName(addr, name string) string {
	host := addr
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		host = addr[i+1:]
	}
	if name == "" || name == host {
		return host
	}
	return fmt.Sprintf("%s (%s)", name, host)
}

// BundleExists returns true if the bundle directory exists on the hub.
func (h *Hub) BundleExists(name string) (bool, error) {
	if err := ValidateBundleName(name); err != nil {
		return false, err
	}
	out, err := h.ssh(fmt.Sprintf(`test -d ~/.flok/bundles/%s && echo yes || echo no`, name))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "yes", nil
}

// CreateBundle creates the directory tree for a new bundle. Fails if it exists.
func (h *Hub) CreateBundle(name string) error {
	if err := ValidateBundleName(name); err != nil {
		return err
	}
	exists, err := h.BundleExists(name)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("bundle %q already exists on hub", name)
	}
	_, err = h.ssh(fmt.Sprintf(`mkdir -p ~/.flok/bundles/%s/data ~/.flok/bundles/%s/paths`, name, name))
	return err
}

// DestroyBundle removes the bundle directory tree on the hub.
// This does NOT remove paths on any machine; it only deletes the hub copy.
func (h *Hub) DestroyBundle(name string) error {
	if err := ValidateBundleName(name); err != nil {
		return err
	}
	_, err := h.ssh(fmt.Sprintf(`rm -rf ~/.flok/bundles/%s`, name))
	return err
}

// ListBundles returns the names of all bundles on the hub, sorted.
func (h *Hub) ListBundles() ([]string, error) {
	out, err := h.ssh(`[ -d ~/.flok/bundles ] && ls -1 ~/.flok/bundles 2>/dev/null || true`)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			names = append(names, line)
		}
	}
	sort.Strings(names)
	return names, nil
}

// PathEntry represents a single tracked path within a bundle.
type PathEntry struct {
	ID        string // sha256 prefix of the tilde-form path
	TildePath string // e.g. ~/dev/foo
}

// ListPaths returns all paths in a bundle.
func (h *Hub) ListPaths(bundle string) ([]PathEntry, error) {
	if err := ValidateBundleName(bundle); err != nil {
		return nil, err
	}
	// Print "<id>\t<tilde-path>" per entry. `find` handles missing/empty dirs
	// without shell-glob errors (zsh `nomatch` makes a bare `paths/*` fail when
	// the directory is empty, e.g. immediately after removing the last path).
	cmd := fmt.Sprintf(
		`find ~/.flok/bundles/%s/paths -maxdepth 1 -type f 2>/dev/null | while IFS= read -r f; do printf '%%s\t%%s\n' "$(basename "$f")" "$(cat "$f")"; done`,
		bundle,
	)
	out, err := h.ssh(cmd)
	if err != nil {
		return nil, err
	}
	var entries []PathEntry
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		entries = append(entries, PathEntry{ID: parts[0], TildePath: parts[1]})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].TildePath < entries[j].TildePath })
	return entries, nil
}

// AddPath registers a path with the bundle on the hub. It creates the data
// directory and writes the path-name file. The actual sync is started by the
// caller via Mutagen.
func (h *Hub) AddPath(bundle, tildePath string) (PathEntry, error) {
	if err := ValidateBundleName(bundle); err != nil {
		return PathEntry{}, err
	}
	if !strings.HasPrefix(tildePath, "~/") && tildePath != "~" && !filepath.IsAbs(tildePath) {
		return PathEntry{}, fmt.Errorf("path must be tilde-form (~/...) or absolute (/...): %s", tildePath)
	}
	id := paths.ID(tildePath)
	// Heredoc avoids shell-escaping the path content. We still trust the bundle
	// name (validated) and the id (hex only).
	cmd := fmt.Sprintf(
		`mkdir -p ~/.flok/bundles/%s/data/%s ~/.flok/bundles/%s/paths && cat > ~/.flok/bundles/%s/paths/%s <<'FLOK_EOF'`+"\n%s\nFLOK_EOF",
		bundle, id, bundle, bundle, id, tildePath,
	)
	if _, err := h.ssh(cmd); err != nil {
		return PathEntry{}, err
	}
	return PathEntry{ID: id, TildePath: tildePath}, nil
}

// RemovePath deletes the data directory and path record for a tracked path.
// The actual sync session must be torn down separately via Mutagen.
func (h *Hub) RemovePath(bundle, tildePath string) error {
	if err := ValidateBundleName(bundle); err != nil {
		return err
	}
	id := paths.ID(tildePath)
	cmd := fmt.Sprintf(
		`rm -rf ~/.flok/bundles/%s/data/%s && rm -f ~/.flok/bundles/%s/paths/%s`,
		bundle, id, bundle, id,
	)
	_, err := h.ssh(cmd)
	return err
}

// HubBundleDataPath returns the path relative to the hub user's home, suitable
// for use as a Mutagen SSH endpoint suffix (Mutagen treats relative paths as
// relative to the remote user's home).
func HubBundleDataPath(bundle, id string) string {
	return fmt.Sprintf(".flok/bundles/%s/data/%s", bundle, id)
}
