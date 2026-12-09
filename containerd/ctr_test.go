// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package containerd

import (
	"slices"
	"testing"
)

func TestBuildImportArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		archive   string
		namespace string
		unpack    bool
	}{
		{
			name:      "unpack false default namespace",
			archive:   "/tmp/docker-archive.tar",
			namespace: "k8s.io",
			unpack:    false,
		},
		{
			name:      "unpack true default namespace",
			archive:   "/tmp/docker-archive.tar",
			namespace: "k8s.io",
			unpack:    true,
		},
		{
			name:      "unpack false custom namespace",
			archive:   "/tmp/docker-archive.tar",
			namespace: "custom",
			unpack:    false,
		},
		{
			name:      "unpack true custom namespace",
			archive:   "/tmp/docker-archive.tar",
			namespace: "custom",
			unpack:    true,
		},
		{
			name:      "unpack false with different archive path",
			archive:   "/var/run/oci-exports/docker-archive.tar",
			namespace: "k8s.io",
			unpack:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			args := buildImportArgs(tc.archive, tc.namespace, tc.unpack)

			// Always present regardless of unpack.
			assertContains(t, args, "-n")
			assertContains(t, args, tc.namespace)
			assertContains(t, args, "--all-platforms")
			assertContains(t, args, "--digests")
			assertContains(t, args, tc.archive)
			assertContains(t, args, "images")
			assertContains(t, args, "import")

			// --no-unpack only when unpack is false.
			if tc.unpack {
				assertNotContains(t, args, "--no-unpack")
			} else {
				assertContains(t, args, "--no-unpack")
			}

			// Verify ordering: -n <ns> images import [--no-unpack] --all-platforms --digests <archive>
			idxN := indexOf(args, "-n")
			idxImages := indexOf(args, "images")
			idxImport := indexOf(args, "import")
			idxAllPlatforms := indexOf(args, "--all-platforms")
			idxDigests := indexOf(args, "--digests")
			idxArchive := indexOf(args, tc.archive)

			if idxN < 0 || idxImages < 0 || idxImport < 0 || idxAllPlatforms < 0 || idxDigests < 0 || idxArchive < 0 {
				t.Fatalf("missing expected arg element, args=%v", args)
			}

			// -n must come before images/import.
			if idxN >= idxImages || idxImages >= idxImport {
				t.Errorf("expected -n before images import, args=%v", args)
			}
			// --all-platforms before --digests before archive.
			if idxAllPlatforms >= idxDigests || idxDigests >= idxArchive {
				t.Errorf("expected --all-platforms before --digests before archive, args=%v", args)
			}
			// If --no-unpack present, it must be between import and --all-platforms.
			if !tc.unpack {
				idxNoUnpack := indexOf(args, "--no-unpack")
				if idxImport >= idxNoUnpack || idxNoUnpack >= idxAllPlatforms {
					t.Errorf("expected --no-unpack between import and --all-platforms, args=%v", args)
				}
			}

			// Archive must be last argument.
			if args[len(args)-1] != tc.archive {
				t.Errorf(
					"expected archive path %q to be last arg, got %q (args=%v)",
					tc.archive,
					args[len(args)-1],
					args,
				)
			}

			// Namespace must immediately follow -n.
			if args[idxN+1] != tc.namespace {
				t.Errorf("expected namespace %q after -n, got %q (args=%v)", tc.namespace, args[idxN+1], args)
			}
		})
	}
}

func TestBuildImportArgs_UnpackTrueAndFalseDifferOnlyInNoUnpack(t *testing.T) {
	t.Parallel()

	archive := "/tmp/docker-archive.tar"
	ns := "k8s.io"

	argsFalse := buildImportArgs(archive, ns, false)
	argsTrue := buildImportArgs(archive, ns, true)

	// Filter out --no-unpack from argsFalse; remaining should equal argsTrue.
	var filtered []string
	for _, a := range argsFalse {
		if a != "--no-unpack" {
			filtered = append(filtered, a)
		}
	}

	if !slices.Equal(filtered, argsTrue) {
		t.Errorf(
			"expected args with --no-unpack filtered to equal unpack=true args\nfalse (filtered): %v\ntrue:             %v",
			filtered,
			argsTrue,
		)
	}
}

func assertContains(t *testing.T, slice []string, want string) {
	t.Helper()
	if !slices.Contains(slice, want) {
		t.Errorf("expected args to contain %q, got %v", want, slice)
	}
}

func assertNotContains(t *testing.T, slice []string, want string) {
	t.Helper()
	if slices.Contains(slice, want) {
		t.Errorf("expected args to NOT contain %q, got %v", want, slice)
	}
}

func indexOf(slice []string, want string) int {
	for i, v := range slice {
		if v == want {
			return i
		}
	}
	return -1
}
