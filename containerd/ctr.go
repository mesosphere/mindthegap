// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package containerd

import (
	"context"
	"fmt"
	"os/exec"
)

type CtrOption func() string

func ImportImageArchive(
	ctx context.Context,
	archivePath, containerdNamespace string,
	unpack bool,
) ([]byte, error) {
	args := buildImportArgs(archivePath, containerdNamespace, unpack)
	//nolint:gosec // Args are fine.
	cmd := exec.CommandContext(ctx, "ctr", args...)
	cmdOutput, err := cmd.CombinedOutput()
	if err != nil {
		return cmdOutput, fmt.Errorf("failed to import image(s) from image archive: %w", err)
	}

	return cmdOutput, nil
}

func buildImportArgs(archivePath, namespace string, unpack bool) []string {
	args := []string{"-n", namespace, "images", "import"}
	if !unpack {
		args = append(args, "--no-unpack")
	}
	args = append(args, "--all-platforms", "--digests", archivePath)
	return args
}
