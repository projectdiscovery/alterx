package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/projectdiscovery/goflags"
	"github.com/stretchr/testify/require"
)

func TestEstimateWarning(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		want     string
		wantWarn bool
	}{
		{"implicit both", []string{"-es", "-p", "only.{{root}}"}, "Estimated Payloads (including duplicates): 1", true},
		{"explicit both", []string{"-estimate", "-mode", "both", "-p", "only.{{root}}"}, "Estimated Payloads (including duplicates): 1", true},
		{"discover", []string{"-es", "-m", "discover"}, "Estimated Payloads (including duplicates): 0", true},
		{"verbose", []string{"-es", "-v", "-m", "discover"}, "Estimated Payloads (including duplicates): 0", true},
		{"default", []string{"-es", "-m", "default", "-p", "only.{{root}}"}, "Estimated Payloads (including duplicates): 1", false},
		{"generate", []string{"-p", "only.{{root}}"}, "only.example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := runAlterx(t, append([]string{"-l", "api.example.com"}, tt.args...)...)
			require.Contains(t, output, tt.want)
			const warning = "mined names are not counted"
			if tt.wantWarn {
				require.Contains(t, output, "WRN")
				require.Contains(t, output, warning)
				require.Contains(t, output, "-m default")
			} else {
				require.NotContains(t, output, warning)
			}
		})
	}
}

func TestEstimateSilent(t *testing.T) {
	output := runAlterx(t, "-l", "api.example.com", "-es", "-silent")
	require.NotContains(t, output, "mined names are not counted")
	require.NotContains(t, output, "Estimated Payloads")
}

func TestEstimateHelp(t *testing.T) {
	output := runAlterx(t, "-h")
	require.Regexp(t, `-es, -estimate[^\n]*excludes mined names`, output)
}

func TestExitCodeOnFailure(t *testing.T) {
	list := filepath.Join(t.TempDir(), "list.txt")
	require.NoError(t, os.WriteFile(list, []byte("api.example.com\ndev.example.com\n"), 0o600))

	t.Run("rules not saved", func(t *testing.T) {
		rules := filepath.Join(t.TempDir(), "missing", "rules.json")
		output, err := execAlterx(t, "-l", list, "-limit", "1", "-save-rules", rules)
		requireExitCode(t, err, 1, output)
		require.Contains(t, output, "failed to save rules")
	})

	t.Run("output not written", func(t *testing.T) {
		if _, err := os.Stat("/dev/full"); err != nil {
			t.Skip("needs /dev/full")
		}
		rules := filepath.Join(t.TempDir(), "rules.json")
		output, err := execAlterx(t, "-l", list, "-o", "/dev/full", "-save-rules", rules)
		requireExitCode(t, err, 1, output)
		require.Contains(t, output, "failed to execute alterx")
	})
}

func requireExitCode(t *testing.T, err error, want int, output string) {
	t.Helper()
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr, "%s", output)
	require.Equal(t, want, exitErr.ExitCode(), "%s", output)
}

func runAlterx(t *testing.T, args ...string) string {
	t.Helper()
	output, err := execAlterx(t, args...)
	require.NoError(t, err, "%s", output)
	return output
}

func execAlterx(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestAlterxHelper$", "--", "-duc"}, args...)...)
	configRoot := t.TempDir()
	cmd.Env = append(os.Environ(),
		"ALTERX_TEST_MAIN=1",
		"XDG_CONFIG_HOME="+configRoot,
		"HOME="+configRoot,
		"home="+configRoot,
		"AppData="+configRoot,
		"USERPROFILE="+configRoot,
	)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func TestAlterxHelper(t *testing.T) {
	if os.Getenv("ALTERX_TEST_MAIN") != "1" {
		return
	}
	goflags.DisableAutoConfigMigration = true
	os.Args = append([]string{"alterx"}, os.Args[3:]...)
	main()
}

func TestNewOutputWriterStdoutOnly(t *testing.T) {
	var stdout bytes.Buffer
	w, closer, err := newOutputWriter("", &stdout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cerr := closer.Close(); cerr != nil {
			t.Errorf("close: %v", cerr)
		}
	})

	if _, err := w.Write([]byte("scanme.sh\n")); err != nil {
		t.Fatal(err)
	}
	if got := stdout.String(); got != "scanme.sh\n" {
		t.Fatalf("stdout = %q, want scanme.sh\\n", got)
	}
}

func TestNewOutputWriterWritesStdoutAndFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.txt")
	var stdout bytes.Buffer
	w, closer, err := newOutputWriter(path, &stdout)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := w.Write([]byte("one.example\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("two.example\n")); err != nil {
		t.Fatal(err)
	}
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}

	if got := stdout.String(); got != "one.example\ntwo.example\n" {
		t.Fatalf("stdout = %q", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != "one.example\ntwo.example\n" {
		t.Fatalf("file = %q", got)
	}
}

func TestNewOutputWriterOpenError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dir", "out.txt")
	_, _, err := newOutputWriter(missing, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected error opening nested missing directory")
	}
	if !strings.Contains(err.Error(), "no-such-dir") && !os.IsNotExist(err) {
		t.Fatalf("unexpected error: %v", err)
	}
}
