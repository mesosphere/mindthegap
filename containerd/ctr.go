// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package containerd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type CtrOption func() string

// ctr command name and argv words. The tests repeat these literals on purpose,
// so a wrong command line fails there instead of following a shared constant.
const (
	ctrCommand    = "ctr"
	ctrImagesArg  = "images"
	ctrImportArg  = "import"
	ctrDigestsArg = "--digests"
)

// ImportImageArchive imports an image archive into containerd with ctr.
// An empty unpackPlatform imports without unpacking (today's behavior), and a
// non-empty one unpacks for that platform.
func ImportImageArchive(
	ctx context.Context,
	archivePath, containerdNamespace, unpackPlatform string,
) ([]byte, error) {
	args := []string{"-n", containerdNamespace, ctrImagesArg, ctrImportArg}
	if unpackPlatform == "" {
		args = append(args, "--no-unpack", "--all-platforms")
	} else {
		args = append(args, "--platform="+unpackPlatform)
	}
	args = append(args, ctrDigestsArg, archivePath)

	//nolint:gosec // Args are fine.
	cmd := exec.CommandContext(ctx, ctrCommand, args...)
	if unpackPlatform != "" {
		// ctr treats CONTAINERD_SNAPSHOTTER as the unpack snapshotter. Leaving it
		// set makes --unpack target that snapshotter instead of containerd's
		// server default. The no-unpack path does not consult it.
		cmd.Env = withoutEnv(os.Environ(), "CONTAINERD_SNAPSHOTTER")
	}
	cmdOutput, err := cmd.CombinedOutput()
	if err != nil {
		return cmdOutput, fmt.Errorf("failed to import image(s) from image archive: %w", err)
	}

	return cmdOutput, nil
}

// withoutEnv returns env with every key=value entry for key removed.
// The result is never nil, so exec.Cmd.Env does not fall back to the process environment.
func withoutEnv(env []string, key string) []string {
	prefix := key + "="
	kept := make([]string, 0, len(env))
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			kept = append(kept, entry)
		}
	}
	return kept
}
