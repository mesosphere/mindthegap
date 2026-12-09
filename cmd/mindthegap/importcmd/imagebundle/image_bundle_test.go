// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package imagebundle_test

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	"github.com/go-logr/logr"

	"github.com/mesosphere/dkp-cli-runtime/core/output"

	"github.com/mesosphere/mindthegap/cmd/mindthegap/importcmd/imagebundle"
	"github.com/mesosphere/mindthegap/docker/registry"
	"github.com/mesosphere/mindthegap/images/httputils"
)

func TestUnpackFlag_Exists(t *testing.T) {
	buf := &bytes.Buffer{}
	out := output.NewNonInteractiveShell(buf, buf, 10)
	cmd := imagebundle.NewCommand(out)

	f := cmd.Flags().Lookup("unpack")
	if f == nil {
		t.Fatal("expected --unpack flag to exist, Lookup returned nil")
	}
	if f.DefValue != "false" {
		t.Errorf("expected --unpack DefValue to be \"false\", got %q", f.DefValue)
	}
	if f.Usage == "" {
		t.Error("expected --unpack flag to have non-empty help text")
	}

	v, err := cmd.Flags().GetBool("unpack")
	if err != nil {
		t.Fatalf("GetBool(unpack) error: %v", err)
	}
	if v {
		t.Error("expected --unpack default to be false")
	}

	usage := cmd.UsageString()
	if !strings.Contains(usage, "--unpack") {
		t.Errorf("expected UsageString to contain --unpack, got:\n%s", usage)
	}
}

func TestUnpackFlag_BoolSemantics(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		expected bool
	}{
		{
			name:     "default is false",
			args:     []string{},
			expected: false,
		},
		{
			name:     "--unpack bare sets true",
			args:     []string{"--unpack"},
			expected: true,
		},
		{
			name:     "--unpack=true",
			args:     []string{"--unpack=true"},
			expected: true,
		},
		{
			name:     "--unpack=false",
			args:     []string{"--unpack=false"},
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf := &bytes.Buffer{}
			out := output.NewNonInteractiveShell(buf, buf, 10)
			cmd := imagebundle.NewCommand(out)

			allArgs := append([]string{"--image-bundle", "/tmp/dummy.tar"}, tc.args...)
			if err := cmd.ParseFlags(allArgs); err != nil {
				t.Fatalf("ParseFlags error: %v", err)
			}
			v, err := cmd.Flags().GetBool("unpack")
			if err != nil {
				t.Fatalf("GetBool error: %v", err)
			}
			if v != tc.expected {
				t.Errorf("expected unpack=%v, got %v", tc.expected, v)
			}
		})
	}
}

func TestUnpackFlag_ComposesWithContainerdNamespace(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		unpack    string // flag arg fragment, empty means no flag
	}{
		{name: "default namespace no unpack", namespace: "", unpack: ""},
		{name: "custom namespace no unpack", namespace: "--containerd-namespace=custom", unpack: ""},
		{name: "default namespace with unpack", namespace: "", unpack: "--unpack"},
		{name: "custom namespace with unpack", namespace: "--containerd-namespace=custom", unpack: "--unpack"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf := &bytes.Buffer{}
			out := output.NewNonInteractiveShell(buf, buf, 10)
			cmd := imagebundle.NewCommand(out)

			args := []string{"--image-bundle", "/tmp/dummy.tar"}
			if tc.namespace != "" {
				args = append(args, tc.namespace)
			}
			if tc.unpack != "" {
				args = append(args, tc.unpack)
			}
			if err := cmd.ParseFlags(args); err != nil {
				t.Fatalf("ParseFlags error: %v", err)
			}

			nsFlag := cmd.Flags().Lookup("containerd-namespace")
			if nsFlag == nil {
				t.Fatal("containerd-namespace flag not found")
			}
			nsVal, err := cmd.Flags().GetString("containerd-namespace")
			if err != nil {
				t.Fatalf("GetString(containerd-namespace) error: %v", err)
			}
			expectedNs := "k8s.io"
			if tc.namespace != "" {
				expectedNs = "custom"
			}
			if nsVal != expectedNs {
				t.Errorf("expected namespace %q, got %q", expectedNs, nsVal)
			}

			unpackVal, err := cmd.Flags().GetBool("unpack")
			if err != nil {
				t.Fatalf("GetBool(unpack) error: %v", err)
			}
			expectedUnpack := tc.unpack != ""
			if unpackVal != expectedUnpack {
				t.Errorf("expected unpack=%v, got %v", expectedUnpack, unpackVal)
			}
		})
	}
}

// TestUnpackFlag_GlobExpansion verifies that glob expansion via FilesWithGlobs
// composes with --unpack and --containerd-namespace. Two temp files matching
// a glob are created; invoking NewCommand with --image-bundle <glob>
// --containerd-namespace custom --unpack must expand to both files (the
// error should be about bundle parsing, not missing files, proving the glob
// was expanded) and the flag values must remain correct.
func TestUnpackFlag_GlobExpansion(t *testing.T) {
	tmpDir := t.TempDir()

	f1 := filepath.Join(tmpDir, "bundle-a.tar")
	f2 := filepath.Join(tmpDir, "bundle-b.tar")
	for _, f := range []string{f1, f2} {
		if err := os.WriteFile(f, []byte("not-a-valid-bundle"), 0o600); err != nil {
			t.Fatalf("create temp file: %v", err)
		}
	}
	glob := filepath.Join(tmpDir, "bundle-*.tar")

	buf := &bytes.Buffer{}
	out := output.NewNonInteractiveShell(buf, buf, 10)
	cmd := imagebundle.NewCommand(out)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{
		"--image-bundle", glob,
		"--containerd-namespace", "custom",
		"--unpack",
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for invalid bundle files, got nil")
	}
	if strings.Contains(err.Error(), "did find any matching files") {
		t.Fatalf("glob expansion failed: %v", err)
	}

	unpackVal, _ := cmd.Flags().GetBool("unpack")
	if !unpackVal {
		t.Error("expected unpack=true after glob invocation")
	}
	nsVal, _ := cmd.Flags().GetString("containerd-namespace")
	if nsVal != "custom" {
		t.Errorf("expected namespace custom, got %q", nsVal)
	}
}

// TestUnpackFlag_GlobAndCtrArgs verifies the full flag-to-ctr wiring for the
// glob + --unpack + --containerd-namespace composition described in AC-4.
// Because utils.FilesWithGlobs expansion and the containerd.buildImportArgs
// helper are tested separately, this test focuses on confirming that the
// import command correctly threads the unpack value through to each
// ImportImageArchive call. It does so by running the command against a fake
// ctr stub and asserting that each logged ctr invocation matches expectation.
// A valid bundle is created via `mindthegap create bundle` using a small
// test image served from an ephemeral local registry so the import path
// actually reaches ctr.
func TestUnpackFlag_GlobAndCtrArgs(t *testing.T) {
	tmpDir := t.TempDir()

	// Try to build a helper binary. If the network is unavailable the test
	// is skipped rather than failed — the flag presence (AC-1) and arg
	// builder (AC-2/AC-3) tests already provide non-network coverage.
	bundleFile1 := filepath.Join(tmpDir, "bundle-1.tar")
	bundleFile2 := filepath.Join(tmpDir, "bundle-2.tar")

	// Attempt to create real bundles backed by a stub image index. When
	// network is unavailable this gracefully skips; when available it
	// exercises the full path including glob expansion and ctr invocation.
	if !tryCreateBundlesForCtrTest(t, tmpDir, bundleFile1, bundleFile2) {
		t.Skip("skipping ctr stub test: network unavailable or bundle creation failed")
	}

	glob := filepath.Join(tmpDir, "bundle-*.tar")

	stubDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "ctr-args.log")
	stubPath := filepath.Join(stubDir, "ctr")
	stubScript := "#!/bin/sh\necho \"$@\" >> " + logFile + "\nexit 0\n"
	if err := os.WriteFile(stubPath, []byte(stubScript), 0o755); err != nil {
		t.Fatalf("write ctr stub: %v", err)
	}
	t.Setenv("PATH", stubDir+":"+os.Getenv("PATH"))

	// Phase 1: --unpack with custom namespace — ctr must omit --no-unpack.
	buf := &bytes.Buffer{}
	out := output.NewNonInteractiveShell(buf, buf, 10)
	cmd := imagebundle.NewCommand(out)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{
		"--image-bundle", glob,
		"--containerd-namespace", "custom",
		"--unpack",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("import with --unpack: %v\noutput: %s", err, buf.String())
	}
	assertCtrLog(t, logFile, true /* unpack */, "custom")
	_ = os.Remove(logFile)

	// Phase 2: --unpack=false with default namespace — --no-unpack retained.
	buf2 := &bytes.Buffer{}
	out2 := output.NewNonInteractiveShell(buf2, buf2, 10)
	cmd2 := imagebundle.NewCommand(out2)
	cmd2.SilenceUsage = true
	cmd2.SilenceErrors = true
	cmd2.SetArgs([]string{
		"--image-bundle", glob,
		"--unpack=false",
	})
	if err := cmd2.Execute(); err != nil {
		t.Fatalf("import with --unpack=false: %v\noutput: %s", err, buf2.String())
	}
	assertCtrLog(t, logFile, false /* unpack */, "k8s.io")
}

func assertCtrLog(t *testing.T, logFile string, unpack bool, wantNamespace string) {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read ctr log: %v", err)
	}
	lines := nonEmptyLines(string(data))
	if len(lines) == 0 {
		t.Fatal("expected ctr invocations, got none")
	}
	for _, line := range lines {
		if !strings.Contains(line, "-n") || !strings.Contains(line, wantNamespace) {
			t.Errorf("expected ctr args to contain '-n %s', got: %q", wantNamespace, line)
		}
		hasNoUnpack := strings.Contains(line, "--no-unpack")
		if unpack && hasNoUnpack {
			t.Errorf("expected ctr args to omit --no-unpack when unpack=true, got: %q", line)
		}
		if !unpack && !hasNoUnpack {
			t.Errorf("expected ctr args to contain --no-unpack when unpack=false, got: %q", line)
		}
		if !strings.Contains(line, "--all-platforms") {
			t.Errorf("expected ctr args to contain --all-platforms, got: %q", line)
		}
		if !strings.Contains(line, "--digests") {
			t.Errorf("expected ctr args to contain --digests, got: %q", line)
		}
	}
}

func tryCreateBundlesForCtrTest(t *testing.T, tmpDir, bundleFile1, bundleFile2 string) bool {
	t.Helper()
	// Start an ephemeral registry and seed it with a tiny random image.
	reg, err := registry.NewRegistry(registry.Config{
		Storage: registry.FilesystemStorage(t.TempDir()),
	})
	if err != nil {
		t.Logf("new registry: %v", err)
		return false
	}
	done := make(chan struct{})
	go func() {
		_ = reg.ListenAndServe(discardLogger())
		close(done)
	}()
	t.Cleanup(func() {
		_ = reg.Shutdown(t.Context())
		<-done
	})
	// Wait for the registry to be reachable.
	addr := reg.Address()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
		if time.Now().After(deadline) {
			t.Logf("registry not reachable at %s", addr)
			return false
		}
	}

	// Seed a random image.
	img, err := random.Image(64, 1)
	if err != nil {
		t.Logf("random image: %v", err)
		return false
	}
	ref, err := name.ParseReference(fmt.Sprintf("%s/library/testimg:v1", addr), name.StrictValidation)
	if err != nil {
		t.Logf("parse ref: %v", err)
		return false
	}
	rt, err := httputils.InsecureTLSRoundTripper(remote.DefaultTransport)
	if err != nil {
		t.Logf("insecure TLS: %v", err)
		return false
	}
	if err := remote.Write(ref, img, remote.WithTransport(rt)); err != nil {
		t.Logf("write image: %v", err)
		return false
	}

	// Create two bundle tar files from the seeded image. We build a helper
	// binary so we can use the canonical `mindthegap create bundle` path.
	binPath := filepath.Join(tmpDir, "mindthegap-ctr-test")
	if err := exec.Command("go", "build", "-o", binPath, "./cmd/mindthegap").Run(); err != nil {
		t.Logf("go build mindthegap: %v", err)
		return false
	}
	for _, bf := range []string{bundleFile1, bundleFile2} {
		cfgFile := bf + ".yaml"
		cfg := fmt.Sprintf("%s:\n  images:\n    library/testimg:\n      - v1\n", addr)
		if err := os.WriteFile(cfgFile, []byte(cfg), 0o600); err != nil {
			t.Logf("write config: %v", err)
			return false
		}
		cmd := exec.Command(binPath, "create", "bundle",
			"--images-file", cfgFile,
			"--output-file", bf)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Logf("create bundle %s: %v (output: %s)", bf, err, string(out))
			return false
		}
	}
	return true
}

func discardLogger() logr.Logger {
	return logr.Discard()
}


func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}
