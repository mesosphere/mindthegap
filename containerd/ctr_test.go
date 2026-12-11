// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package containerd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const ctrPrintArgsScript = `#!/bin/sh
printf '%s\n' "$@"
`

const ctrFailScript = `#!/bin/sh
echo boom
exit 1
`

func TestImportImageArchive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ctr argument capture uses a shell script")
	}

	tests := []struct {
		name           string
		unpackPlatform string
		want           []string
	}{
		{
			name:           "no unpack",
			unpackPlatform: "",
			want: []string{
				"-n", "k8s.io", "images", "import",
				"--no-unpack", "--all-platforms", "--digests", "/tmp/archive.tar",
			},
		},
		{
			name:           "unpack",
			unpackPlatform: "linux/amd64",
			want: []string{
				"-n", "k8s.io", "images", "import",
				"--platform=linux/amd64", "--digests", "/tmp/archive.tar",
			},
		},
		{
			name:           "unpack with variant",
			unpackPlatform: "linux/amd64/v3",
			want: []string{
				"-n", "k8s.io", "images", "import",
				"--platform=linux/amd64/v3", "--digests", "/tmp/archive.tar",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			//nolint:gosec // fake ctr must be executable
			require.NoError(t, os.WriteFile(filepath.Join(dir, "ctr"), []byte(ctrPrintArgsScript), 0o755))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			out, err := ImportImageArchive(
				context.Background(), "/tmp/archive.tar", "k8s.io", tt.unpackPlatform,
			)
			require.NoError(t, err)
			got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			require.Equal(t, tt.want, got)
		})
	}
}

const ctrSnapshotterScript = `#!/bin/sh
if [ -n "${CONTAINERD_SNAPSHOTTER+x}" ]; then
  printf 'snap:%s\n' "$CONTAINERD_SNAPSHOTTER"
else
  printf 'snap:unset\n'
fi
printf 'path:%s\n' "$PATH"
`

func TestImportImageArchiveSnapshotterEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ctr argument capture uses a shell script")
	}

	dir := t.TempDir()
	//nolint:gosec // fake ctr must be executable
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ctr"), []byte(ctrSnapshotterScript), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CONTAINERD_SNAPSHOTTER", "stargz")

	t.Run("unpack drops it", func(t *testing.T) {
		out, err := ImportImageArchive(context.Background(), "/tmp/archive.tar", "k8s.io", "linux/amd64")
		require.NoError(t, err)
		require.Contains(t, string(out), "snap:unset")
		require.Contains(t, string(out), "path:"+dir)
	})

	t.Run("no unpack keeps it", func(t *testing.T) {
		out, err := ImportImageArchive(context.Background(), "/tmp/archive.tar", "k8s.io", "")
		require.NoError(t, err)
		require.Contains(t, string(out), "snap:stargz")
		require.Contains(t, string(out), "path:"+dir)
	})
}

func TestImportImageArchiveCtrError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ctr argument capture uses a shell script")
	}

	dir := t.TempDir()
	//nolint:gosec // fake ctr must be executable
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ctr"), []byte(ctrFailScript), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	out, err := ImportImageArchive(context.Background(), "/tmp/archive.tar", "k8s.io", "")
	require.ErrorContains(t, err, "failed to import image(s) from image archive")
	require.Equal(t, "boom\n", string(out))
}
