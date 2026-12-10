// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package containerd

import (
	"context"
	"fmt"
	"os/exec"
)

type CtrOption func() string

// ImportImageArchive imports an image archive into containerd with ctr.
// An empty unpackPlatform imports without unpacking (today's behavior), and a
// non-empty one unpacks for that platform.
func ImportImageArchive(
	ctx context.Context,
	archivePath, containerdNamespace, unpackPlatform string,
) ([]byte, error) {
	args := []string{"-n", containerdNamespace, "images", "import"}
	if unpackPlatform == "" {
		args = append(args, "--no-unpack", "--all-platforms")
	} else {
		args = append(args, "--platform="+unpackPlatform)
	}
	args = append(args, "--digests", archivePath)

	//nolint:gosec // Args are fine.
	cmd := exec.CommandContext(ctx, "ctr", args...)
	cmdOutput, err := cmd.CombinedOutput()
	if err != nil {
		return cmdOutput, fmt.Errorf("failed to import image(s) from image archive: %w", err)
	}

	return cmdOutput, nil
}
