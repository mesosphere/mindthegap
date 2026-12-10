// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package imagebundle

import (
	"errors"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/stretchr/testify/require"
)

func TestUnpackPlatformFromImage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		os      string
		arch    string
		variant string
		want    string
		errSub  string
	}{
		{name: "os and architecture", os: "linux", arch: "amd64", want: "linux/amd64"},
		{name: "variant", os: "linux", arch: "amd64", variant: "v9", want: "linux/amd64/v9"},
		{
			name:   "empty architecture",
			os:     "linux",
			arch:   "",
			errSub: "image config does not declare os and architecture",
		},
		{
			name:   "empty os",
			os:     "",
			arch:   "amd64",
			errSub: "image config does not declare os and architecture",
		},
		{
			name:    "invalid variant",
			os:      "linux",
			arch:    "amd64",
			variant: "v9/evil",
			errSub:  `invalid platform component "v9/evil"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			img, err := random.Image(64, 1)
			require.NoError(t, err)
			cfg, err := img.ConfigFile()
			require.NoError(t, err)
			cfg.OS = tt.os
			cfg.Architecture = tt.arch
			cfg.Variant = tt.variant
			img, err = mutate.ConfigFile(img, cfg)
			require.NoError(t, err)

			got, err := unpackPlatformFromImage(img)
			if tt.errSub != "" {
				require.ErrorContains(t, err, tt.errSub)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestUnpackPlatformFromImageConfigError(t *testing.T) {
	t.Parallel()

	_, err := unpackPlatformFromImage(brokenConfigImage{})
	require.ErrorContains(t, err, "config unreadable")
}

type brokenConfigImage struct {
	v1.Image
}

func (brokenConfigImage) ConfigFile() (*v1.ConfigFile, error) {
	return nil, errors.New("config unreadable")
}
