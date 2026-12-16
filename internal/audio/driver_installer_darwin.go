//go:build darwin

package audio

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

const appleScriptRunAdmin = `on run argv
	set shellCmd to item 1 of argv
	set promptMsg to item 2 of argv
	if promptMsg is "" then
		do shell script shellCmd with administrator privileges
	else
		do shell script shellCmd with prompt promptMsg with administrator privileges
	end if
end run`

func runPrivilegedShellScript(ctx context.Context, script, prompt string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", appleScriptRunAdmin, "--", script, prompt)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	if isUserCanceledError(msg) {
		return ErrDriverInstallCanceled
	}
	if msg != "" {
		return fmt.Errorf("audio: privileged driver operation failed: %s", msg)
	}
	return fmt.Errorf("audio: privileged driver operation failed: %w", err)
}

func isUserCanceledError(output string) bool {
	lower := strings.ToLower(output)
	return strings.Contains(lower, "(-128)") ||
		strings.Contains(lower, "user canceled") ||
		strings.Contains(lower, "用户已取消")
}
