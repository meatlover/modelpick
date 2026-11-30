package archtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBinary is what the stub `go` and the stub deploy-local.sh produce. It
// prints a version and records the HOME it ran with, so a test can tell
// whether the install script handed it a throwaway one.
const fakeBinary = `#!/bin/sh
echo "$HOME" >> "$FAKE_HOME_LOG"
case "$1" in
version) echo "modelpick $FAKE_VERSION" ;;
help) echo "usage:" ;;
esac
`

// installRig is a temp repo holding a copy of the real scripts/mteam-install.sh
// with a stub deploy-local.sh and a stub `go` on PATH, so the script's own
// logic runs without building anything.
type installRig struct {
	repo, bin, installDir, homeLog string
	lc                             string // the stub launchctl's state dir
	env                            []string
}

func newInstallRig(t *testing.T, deployInstalls string) *installRig {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	r := &installRig{repo: t.TempDir(), bin: t.TempDir(), installDir: t.TempDir(), lc: t.TempDir()}
	r.homeLog = filepath.Join(t.TempDir(), "home.log")
	script, err := os.ReadFile(filepath.Join(root, "scripts/mteam-install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, r.repo, "scripts/mteam-install.sh", string(script))
	mustWrite(t, r.repo, "fakebinary", fakeBinary)
	// deploy-local.sh stub: "builds" cmd/modelpick/modelpick and installs
	// deployInstalls (the same bytes, or different ones) as the install does,
	// by temp file and rename.
	mustWrite(t, r.repo, "scripts/deploy-local.sh", `#!/bin/bash
set -eu
mkdir -p cmd/modelpick
cp fakebinary cmd/modelpick/modelpick
chmod 755 cmd/modelpick/modelpick
tmp=$(mktemp "$MODELPICK_INSTALL_DIR/.modelpick.tmp.XXXXXX")
`+deployInstalls+`
chmod 755 "$tmp"
mv -f "$tmp" "$MODELPICK_INSTALL_DIR/modelpick"
`)
	// go stub: `go build -o <out> …` writes the fake binary, or fails when
	// FAKE_GO_FAIL is set.
	mustWrite(t, r.bin, "go", `#!/bin/sh
[ -z "${FAKE_GO_FAIL:-}" ] || exit 1
[ "$1" = build ] && [ "$2" = -o ] || exit 2
cp fakebinary "$3"
chmod 755 "$3"
`)
	// launchctl stub: a job in $FAKE_LC (list, program, port, pid). kickstart
	// gives it a new pid unless FAKE_LC_STUCK is set, and logs the call.
	mustWrite(t, r.bin, "launchctl", `#!/bin/sh
case "$1" in
list) cat "$FAKE_LC/list" 2>/dev/null ;;
print)
	[ -f "$FAKE_LC/program" ] || exit 113
	printf 'x = {\n\tprogram = %s\n\targuments = {\n\t\t%s\n\t\tui\n\t\t--service\n\t\t--port\n\t\t%s\n\t}\n\tpid = %s\n}\n' \
		"$(cat "$FAKE_LC/program")" "$(cat "$FAKE_LC/program")" "$(cat "$FAKE_LC/port")" "$(cat "$FAKE_LC/pid")" ;;
kickstart)
	echo "$*" >> "$FAKE_LC/kicks"
	[ -n "${FAKE_LC_STUCK:-}" ] || echo $(($(cat "$FAKE_LC/pid") + 1)) > "$FAKE_LC/pid" ;;
esac
`)
	// curl stub: answers FAKE_CURL_CODE (401, as the page does without its
	// token) and records the URL.
	mustWrite(t, r.bin, "curl", `#!/bin/sh
for a; do u=$a; done
echo "$u" >> "$FAKE_LC/curls"
printf '%s' "${FAKE_CURL_CODE:-401}"
`)
	for _, n := range []string{"go", "launchctl", "curl"} {
		if err := os.Chmod(filepath.Join(r.bin, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.env = append(cleanEnv(),
		"PATH="+r.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"MODELPICK_INSTALL_DIR="+r.installDir,
		"FAKE_HOME_LOG="+r.homeLog,
		"FAKE_LC="+r.lc,
		"FAKE_VERSION=20261126-abc123",
		"HOME="+filepath.Join(t.TempDir(), "real-home"))
	return r
}

func (r *installRig) run(t *testing.T, extra []string, args ...string) (string, error) {
	t.Helper()
	// Run it as mteamd does: `sh scripts/mteam-install.sh <env>` from the
	// checkout.
	cmd := exec.Command("sh", append([]string{"scripts/mteam-install.sh"}, args...)...)
	cmd.Dir = r.repo
	cmd.Env = append(r.env, extra...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// homes returns every HOME a fake binary ran with.
func (r *installRig) homes(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(r.homeLog)
	if err != nil {
		t.Fatalf("no binary ran: %v", err)
	}
	return strings.Fields(string(b))
}

func (r *installRig) wantThrowawayHomes(t *testing.T) {
	t.Helper()
	realHome := ""
	for _, kv := range r.env {
		if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			realHome = v
		}
	}
	hs := r.homes(t)
	if len(hs) == 0 {
		t.Fatal("no binary ran")
	}
	for _, h := range hs {
		if h == realHome || strings.HasPrefix(h, realHome+"/") {
			t.Errorf("a binary ran with the real HOME %q: it could read ~/.config/modelpick", h)
		}
	}
}

// uiJob registers a launchd job running the installed modelpick ui at pid
// 100 on port 8793, under a label like the example plist's.
func (r *installRig) uiJob(t *testing.T, program string) {
	t.Helper()
	mustWrite(t, r.lc, "list", "100\t0\tcom.example.modelpick-ui\n-\t0\tcom.example.other\n")
	mustWrite(t, r.lc, "program", program)
	mustWrite(t, r.lc, "port", "8793")
	mustWrite(t, r.lc, "pid", "100")
}

func (r *installRig) kicks(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(r.lc, "kicks"))
	return string(b)
}

const sameBytes = `cp cmd/modelpick/modelpick "$tmp"`

// TestMteamInstallStaging: staging builds and runs the binary, installs
// nothing, and fails when the build does.
func TestMteamInstallStaging(t *testing.T) {
	r := newInstallRig(t, sameBytes)
	out, err := r.run(t, nil, "staging")
	if err != nil || !strings.Contains(out, "staging: built and ran modelpick 20261126-abc123") {
		t.Fatalf("staging: %v\n%s", err, out)
	}
	if ents, _ := os.ReadDir(r.installDir); len(ents) != 0 {
		t.Errorf("staging touched the install dir: %v", ents)
	}
	r.wantThrowawayHomes(t)

	if out, err := r.run(t, []string{"FAKE_GO_FAIL=1"}, "staging"); err == nil {
		t.Errorf("a failed build passed staging:\n%s", out)
	}
}

// TestMteamInstallProduction: production installs through deploy-local.sh and
// proves the installed binary is the build; each way it can be wrong exits
// non-zero, which is what makes mteam roll back.
func TestMteamInstallProduction(t *testing.T) {
	t.Run("installed is the build", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		out, err := r.run(t, []string{"MTEAM_INSTALL_VERSION=abc123deadbeef"}, "production")
		if err != nil || !strings.Contains(out, "production: "+r.installDir+"/modelpick runs modelpick 20261126-abc123") {
			t.Fatalf("production: %v\n%s", err, out)
		}
		r.wantThrowawayHomes(t)
	})
	t.Run("installed bytes differ from the build", func(t *testing.T) {
		r := newInstallRig(t, `printf '#!/bin/sh\necho "modelpick 20261126-abc123"\n' > "$tmp"`)
		if out, err := r.run(t, nil, "production"); err == nil {
			t.Errorf("an installed binary that is not the build passed:\n%s", out)
		}
	})
	t.Run("the build is another commit", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		out, err := r.run(t, []string{"MTEAM_INSTALL_VERSION=ffffffdeadbeef"}, "production")
		if err == nil || !strings.Contains(out, "not commit ffffffdeadbeef") {
			t.Errorf("a build of another commit passed: %v\n%s", err, out)
		}
	})
	t.Run("a build without VCS info is accepted", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		out, err := r.run(t, []string{"FAKE_VERSION=dev", "MTEAM_INSTALL_VERSION=ffffffdeadbeef"}, "production")
		if err != nil {
			t.Errorf("a detached-worktree build (version dev) failed: %v\n%s", err, out)
		}
	})
	t.Run("the ui service is kickstarted and answers", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		r.uiJob(t, filepath.Join(r.installDir, "modelpick"))
		out, err := r.run(t, nil, "production")
		if err != nil || !strings.Contains(out, "com.example.modelpick-ui restarted, pid 101, port 8793 answers") {
			t.Fatalf("production: %v\n%s", err, out)
		}
		if k := r.kicks(t); strings.Count(k, "kickstart -k") != 1 || !strings.Contains(k, "/com.example.modelpick-ui") {
			t.Errorf("want one kickstart -k of the ui job, got %q", k)
		}
		if c, _ := os.ReadFile(filepath.Join(r.lc, "curls")); !strings.Contains(string(c), "http://127.0.0.1:8793/") {
			t.Errorf("the port was not asked: %q", c)
		}
	})
	t.Run("a ui job running another binary is left alone", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		r.uiJob(t, "/elsewhere/modelpick")
		if out, err := r.run(t, nil, "production"); err != nil || r.kicks(t) != "" {
			t.Errorf("production: %v, kicks %q\n%s", err, r.kicks(t), out)
		}
	})
	t.Run("an empty label list restarts nothing", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		r.uiJob(t, filepath.Join(r.installDir, "modelpick"))
		if out, err := r.run(t, []string{"MODELPICK_INSTALL_UI_LABEL="}, "production"); err != nil || r.kicks(t) != "" {
			t.Errorf("production: %v, kicks %q\n%s", err, r.kicks(t), out)
		}
	})
	t.Run("a ui that does not answer fails the install", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		r.uiJob(t, filepath.Join(r.installDir, "modelpick"))
		out, err := r.run(t, []string{"FAKE_CURL_CODE=000", "MODELPICK_INSTALL_UI_TRIES=2"}, "production")
		if err == nil || !strings.Contains(out, "did not come back") {
			t.Errorf("a dead ui passed: %v\n%s", err, out)
		}
	})
	t.Run("a ui that keeps its pid fails the install", func(t *testing.T) {
		r := newInstallRig(t, sameBytes)
		r.uiJob(t, filepath.Join(r.installDir, "modelpick"))
		out, err := r.run(t, []string{"FAKE_LC_STUCK=1", "MODELPICK_INSTALL_UI_TRIES=2"}, "production")
		if err == nil || !strings.Contains(out, "did not come back") {
			t.Errorf("an unrestarted ui passed: %v\n%s", err, out)
		}
	})
	t.Run("deploy fails", func(t *testing.T) {
		r := newInstallRig(t, `exit 1`)
		if out, err := r.run(t, nil, "production"); err == nil {
			t.Errorf("a failed deploy passed:\n%s", out)
		}
	})
}

// TestMteamInstallUsage: anything but staging or production is a usage error
// (exit 2) that builds and installs nothing.
func TestMteamInstallUsage(t *testing.T) {
	r := newInstallRig(t, sameBytes)
	for _, args := range [][]string{nil, {"prod"}} {
		out, err := r.run(t, nil, args...)
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 2 {
			t.Errorf("args %v: want exit 2, got %v\n%s", args, err, out)
		}
	}
	if _, err := os.Stat(r.homeLog); err == nil {
		t.Error("a usage error ran a binary")
	}
}
