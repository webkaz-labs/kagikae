package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/envprofile"
)

const codexTUIEnvReference = ".kae-app-server-env"

// The socket scopes fingerprints to this server without storing ambient values.
func codexTUITerminalManifest(socket, binary string, passEnv []string) string {
	if path, err := exec.LookPath(binary); err == nil {
		if absolute, err := filepath.Abs(path); err == nil {
			binary = absolute
			if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
				binary = resolved
			}
		}
	}
	digests := []string{codexTUIHash(socket + "\x00terminal-local-v3\x00" + binary)}
	for _, name := range envprofile.CodexTerminalComparedEnv() {
		value, present := os.LookupEnv(name)
		if present && !slices.Contains(passEnv, name) {
			digests = append(digests, codexTUIHash(socket+"\x00"+name+"="+value))
		} else {
			digests = append(digests, codexTUIHash(socket+"\x00"+name))
		}
	}
	// The launcher's locale does not affect reuse unless a terminal selects
	// it as private task context.
	for _, name := range envprofile.CodexTerminalLocaleEnv() {
		value := name
		if slices.Contains(passEnv, name) {
			value += "=executor-only"
		}
		digests = append(digests, codexTUIHash(socket+"\x00"+value))
	}
	return strings.Join(digests, "\n")
}

func codexTUIHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func codexTUIChangedEnv(home, key, manifest string) []string {
	names := append(envprofile.CodexTerminalComparedEnv(), envprofile.CodexTerminalLocaleEnv()...)
	limit := int64((len(names)+1)*(2*sha256.Size+1) - 1)
	old, err := readCodexTUIPrivateRecord(context.Background(), filepath.Join(home, codexTUIEnvReference), limit)
	if err != nil || codexTUIHash(old) != key {
		return nil
	}
	before := strings.Split(old, "\n")
	after := strings.Split(manifest, "\n")
	if len(before) != len(after) || before[0] != after[0] {
		return nil
	}
	var changed []string
	for i, name := range names {
		if before[i+1] != after[i+1] {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	return changed
}
