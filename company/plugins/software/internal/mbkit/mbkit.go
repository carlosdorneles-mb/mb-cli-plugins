// Package mbkit logs through the mbkit binary so plugin lines follow --quiet
// and --verbose and land in mb.log under the same run id.
package mbkit

import (
	"os"
	"os/exec"
)

// logArgs builds the mbkit command line. attrs alternate key, value, as the
// callers write them; mbkit wants each one as a single key=value argument.
// A trailing key without a value is dropped.
func logArgs(level, msg string, attrs []string) []string {
	// The message may start with "--", a flag named in an error for example.
	args := []string{"log", level, "--", msg}
	for i := 0; i+1 < len(attrs); i += 2 {
		args = append(args, attrs[i]+"="+attrs[i+1])
	}
	return args
}

// Log runs "mbkit log <level> -- <msg> <key=value...>". mbkit reads MB_QUIET,
// MB_VERBOSE, MB_RUN_ID and MB_PLUGIN from the inherited environment.
// Attributes (alternating key, value) carry outside data, never the message.
func Log(level, msg string, attrs ...string) {
	cmd := exec.Command("mbkit", logArgs(level, msg, attrs)...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	// A failed log never fails the plugin; the manifest's requires already
	// makes mb refuse to run without mbkit.
	_ = cmd.Run()
}
