// Copyright 2021 D2iQ, Inc. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package imagebundle_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/strslice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	specs "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/mesosphere/mindthegap/archive"
	importimagebundle "github.com/mesosphere/mindthegap/cmd/mindthegap/importcmd/imagebundle"
	"github.com/mesosphere/mindthegap/cmd/mindthegap/utils"
	"github.com/mesosphere/mindthegap/test/e2e/helpers"
)

var _ = Describe("Import Bundle", Label("import"), Serial, func() {
	DescribeTable(
		"Success",
		func(image, opsys, arch, expectedDigest string) {
			tmpDir := GinkgoT().TempDir()

			bundleFile := filepath.Join(tmpDir, "image-bundle.tar")

			imagesFile := filepath.Join(tmpDir, "image-bundle.txt")
			Expect(os.WriteFile(imagesFile, []byte(image), 0o600)).To(Succeed())

			helpers.CreateBundleImages(
				GinkgoT(),
				bundleFile,
				imagesFile,
				opsys+"/"+arch,
			)

			bin, found := artifacts.SelectBinary("mindthegap", opsys, arch)
			Expect(found).To(BeTrue())
			Expect(
				utils.CopyFile(
					bin.Path,
					filepath.Join(tmpDir, "mindthegap"),
				),
			).To(Succeed())

			tarToCopy := filepath.Join(tmpDir, "copy.tar")
			Expect(archive.ArchiveDirectory(tmpDir, tarToCopy)).To(Succeed())
			f, err := os.Open(tarToCopy)
			Expect(err).NotTo(HaveOccurred())

			dc, err := helpers.NewDockerClient()
			if errors.Is(err, helpers.ErrDockerDaemonNotAccessible) {
				Skip(fmt.Sprintf("Docker daemon is not accessible: %v", err))
			}
			DeferCleanup(dc.Close)

			ctx := context.Background()

			c, err := dc.StartContainerWithPlatform(
				ctx,
				container.Config{
					Image:      "ghcr.io/nutanix-cloud-native/kind-node:v1.37.4",
					Entrypoint: strslice.StrSlice{"containerd"},
				},
				&specs.Platform{OS: opsys, Architecture: arch},
			)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(c.Stop, ctx)

			Expect(c.CopyTo(ctx, "/tmp", f)).To(Succeed())

			exitCode, err := c.Exec(
				ctx,
				GinkgoWriter,
				GinkgoWriter,
				"/tmp/mindthegap",
				"import",
				"image-bundle",
				"--image-bundle",
				filepath.Join("/tmp", filepath.Base(bundleFile)),
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(exitCode).To(Equal(0))

			var outBuf, errBuf bytes.Buffer

			exitCode, err = c.Exec(
				ctx,
				&outBuf,
				&errBuf,
				"crictl",
				"inspecti",
				"-q",
				"-o", "go-template",
				"--template", "{{.status.id}}",
				image,
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(exitCode).To(Equal(0))

			Expect(strings.TrimSpace(outBuf.String())).
				To(Equal("sha256:" + expectedDigest))
		},

		Entry(
			"FIPS linux/amd64",
			"mesosphere/kube-apiserver:v1.24.4_fips.0",
			"linux",
			"amd64",
			"c4c4421f5e2ee9c34b4c85b0d00d17fea04d148f42f10a2ff9c2ff64784a098b",
		),
		Entry(
			"CAPA linux/amd64",
			"registry.k8s.io/cluster-api-aws/cluster-api-aws-controller:v1.5.1",
			"linux",
			"amd64",
			"da0be714be8c1a615bfcb0bb31184c4c2448db0ca0e58bb00be50aeec70bcf41",
		),
		Entry(
			"CAPA linux/arm64",
			"registry.k8s.io/cluster-api-aws/cluster-api-aws-controller:v1.5.1",
			"linux",
			"arm64",
			"fad2d7abb2da9b011072bed909fac04a1dc7f6dd29d2699c3d29a6b139e53559",
		),
	)

	It("Bundle does not exist", func() {
		cmd := helpers.NewCommand(GinkgoT(), importimagebundle.NewCommand)

		cmd.SetArgs([]string{
			"--image-bundle", "non-existent-file",
		})

		Expect(
			cmd.Execute(),
		).To(MatchError(fmt.Sprintf("did find any matching files for %q", "non-existent-file")))
	})

	It("Bundle file exists, is a tarball, but not an image bundle", func() {
		tmpDir := GinkgoT().TempDir()
		nonBundleFile := filepath.Join(tmpDir, "image-bundle.tar")

		Expect(archive.ArchiveDirectory("testdata", nonBundleFile)).To(Succeed())

		cmd := helpers.NewCommand(GinkgoT(), importimagebundle.NewCommand)

		cmd.SetArgs([]string{
			"--image-bundle", nonBundleFile,
		})

		Expect(
			cmd.Execute(),
		).To(MatchError("no bundle configuration(s) found: please check that you have specified valid air-gapped bundle(s)"))
	})

	It("Bundle file exists but is a compressed tarball", func() {
		tmpDir := GinkgoT().TempDir()
		nonBundleFile := filepath.Join(tmpDir, "image-bundle.tar.gz")
		Expect(archive.ArchiveDirectory("testdata", nonBundleFile)).To(Succeed())

		cmd := helpers.NewCommand(GinkgoT(), importimagebundle.NewCommand)

		cmd.SetArgs([]string{
			"--image-bundle", nonBundleFile,
		})

		Expect(
			cmd.Execute(),
		).To(MatchError(ContainSubstring("compressed tar archives (.tar.gz) are not supported")))
	})

	Describe("Unpack on import (containerd 2.x)", Label("containerd2"), func() {
		It("image imported with --unpack is visible via ctr images check -q", func() {
			if os.Getenv("CONTAINERD2_E2E") == "" {
				Skip("skipped: set CONTAINERD2_E2E=1 to run containerd 2.x unpack verification")
			}

			tmpDir := GinkgoT().TempDir()

			bundleFile := filepath.Join(tmpDir, "image-bundle.tar")

			// Use the same busybox image as the ticket reproduction but
			// parameterised for the e2e environment. helpers.CreateBundleImages
			// will create a bundle backed by the temp local registry seed when
			// the test runs inside the kind-node container.
			image := "docker.io/library/busybox:1.36"
			Expect(os.WriteFile(filepath.Join(tmpDir, "busybox-image.txt"), []byte(image), 0o600)).To(Succeed())

			helpers.CreateBundleImages(
				GinkgoT(),
				bundleFile,
				filepath.Join(tmpDir, "busybox-image.txt"),
				"linux/"+"amd64",
			)

			bin, found := artifacts.SelectBinary("mindthegap", "linux", "amd64")
			Expect(found).To(BeTrue())
			Expect(
				utils.CopyFile(
					bin.Path,
					filepath.Join(tmpDir, "mindthegap"),
				),
			).To(Succeed())

			tarToCopy := filepath.Join(tmpDir, "copy.tar")
			Expect(archive.ArchiveDirectory(tmpDir, tarToCopy)).To(Succeed())
			f, err := os.Open(tarToCopy)
			Expect(err).NotTo(HaveOccurred())

			dc, err := helpers.NewDockerClient()
			if errors.Is(err, helpers.ErrDockerDaemonNotAccessible) {
				Skip(fmt.Sprintf("Docker daemon is not accessible: %v", err))
			}
			DeferCleanup(dc.Close)

			ctx := context.Background()

			// kind-node v1.37.4 ships containerd 2.x, which is required to
			// exercise the containerd/containerd#8837 behaviour (ctr images
			// check -q only lists unpacked images).
			c, err := dc.StartContainerWithPlatform(
				ctx,
				container.Config{
					Image:      "ghcr.io/nutanix-cloud-native/kind-node:v1.37.4",
					Entrypoint: strslice.StrSlice{"containerd"},
				},
				&specs.Platform{OS: "linux", Architecture: "amd64"},
			)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(c.Stop, ctx)

			Expect(c.CopyTo(ctx, "/tmp", f)).To(Succeed())

			verifyCheck := func(withUnpack bool) (checkOutput string, quietOutput string) {
				args := []string{
					"/tmp/mindthegap",
					"import",
					"image-bundle",
					"--image-bundle",
					filepath.Join("/tmp", filepath.Base(bundleFile)),
				}
				if withUnpack {
					args = append(args, "--unpack")
				}
				var importOut, importErr bytes.Buffer
				exitCode, err := c.Exec(ctx, &importOut, &importErr, args...)
				Expect(err).NotTo(HaveOccurred())
				Expect(exitCode).To(Equal(0), "import failed: stdout=%s stderr=%s", importOut.String(), importErr.String())

				imageFilter := "name==" + image

				var checkBuf, checkErrBuf bytes.Buffer
				exitCode, err = c.Exec(ctx, &checkBuf, &checkErrBuf,
					"ctr", "-n", "k8s.io", "images", "check", imageFilter)
				Expect(err).NotTo(HaveOccurred())
				Expect(exitCode).To(Equal(0))

				var quietBuf, quietErrBuf bytes.Buffer
				exitCode, err = c.Exec(ctx, &quietBuf, &quietErrBuf,
					"ctr", "-n", "k8s.io", "images", "check", "-q", imageFilter)
				Expect(err).NotTo(HaveOccurred())
				Expect(exitCode).To(Equal(0))

				return checkBuf.String(), quietBuf.String()
			}

			// Without --unpack: UNPACKED should be false and -q output empty
			// (containerd 2.x semantics from containerd#8837).
			checkOut, quietOut := verifyCheck(false)
			Expect(checkOut).To(ContainSubstring("UNPACKED"))
			Expect(checkOut).To(ContainSubstring("false"))
			Expect(strings.TrimSpace(quietOut)).To(BeEmpty(),
				"without --unpack, ctr images check -q should be empty on containerd 2.x, got: %q (check output: %q)", quietOut, checkOut)

			// With --unpack: UNPACKED true and -q should list the image.
			checkOut, quietOut = verifyCheck(true)
			Expect(checkOut).To(ContainSubstring("UNPACKED"))
			Expect(checkOut).To(ContainSubstring("true"))
			Expect(strings.TrimSpace(quietOut)).NotTo(BeEmpty(),
				"with --unpack, ctr images check -q should list the image on containerd 2.x (check output: %q)", checkOut)
			Expect(quietOut).To(ContainSubstring("busybox"))
		})
	})
})
