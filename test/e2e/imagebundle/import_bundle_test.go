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
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/strslice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	specs "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/mesosphere/mindthegap/archive"
	importimagebundle "github.com/mesosphere/mindthegap/cmd/mindthegap/importcmd/imagebundle"
	"github.com/mesosphere/mindthegap/cmd/mindthegap/utils"
	mtgconfig "github.com/mesosphere/mindthegap/config"
	"github.com/mesosphere/mindthegap/test/e2e/helpers"
)

const kindNodeImage = "ghcr.io/nutanix-cloud-native/kind-node:v1.37.4"

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

var _ = Describe("Import Bundle", Label("import"), Serial, func() {
	// startKindNode copies the mindthegap binary and tmpDir into a privileged
	// kind-node container. The transfer tar is written outside tmpDir so a second
	// call on the same directory does not archive the previous tar into itself.
	startKindNode := func(tmpDir, opsys, arch string) *helpers.Container {
		bin, found := artifacts.SelectBinary("mindthegap", opsys, arch)
		Expect(found).To(BeTrue())
		Expect(utils.CopyFile(bin.Path, filepath.Join(tmpDir, "mindthegap"))).To(Succeed())

		transferDir := GinkgoT().TempDir()
		tarToCopy := filepath.Join(transferDir, "copy.tar")
		Expect(archive.ArchiveDirectory(tmpDir, tarToCopy)).To(Succeed())
		f, err := os.Open(tarToCopy)
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = f.Close() }()

		dc, err := helpers.NewDockerClient()
		if errors.Is(err, helpers.ErrDockerDaemonNotAccessible) {
			msg := fmt.Sprintf("Docker daemon is not accessible: %v", err)
			if os.Getenv("CI") != "" {
				Fail(msg)
			}
			Skip(msg)
		}
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(dc.Close)

		ctx := context.Background()
		c, err := dc.StartContainerWithPlatform(
			ctx,
			container.Config{
				Image:      kindNodeImage,
				Entrypoint: strslice.StrSlice{"containerd"},
				Volumes:    map[string]struct{}{"/var/lib/containerd": {}},
			},
			container.HostConfig{Privileged: true},
			&specs.Platform{OS: opsys, Architecture: arch},
		)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(c.Stop, ctx)

		Expect(c.CopyTo(ctx, "/tmp", f)).To(Succeed())

		var versionOut, versionErr bytes.Buffer
		exitCode, err := c.Exec(ctx, &versionOut, &versionErr, "containerd", "--version")
		Expect(err).NotTo(HaveOccurred())
		Expect(exitCode).To(Equal(0))
		Expect(versionOut.String() + versionErr.String()).To(MatchRegexp(`\bv2\.`))

		// containerd --version does not mean the daemon is accepting RPCs.
		// ctr version exits 0 only after the server answers. The deadline is
		// passed into Exec so a hung ctr is cancelled instead of waiting forever.
		readyTimeout := 60 * time.Second
		probeCtx, probeCancel := context.WithTimeout(ctx, readyTimeout)
		defer probeCancel()
		Eventually(func() error {
			var stdout, stderr bytes.Buffer
			code, execErr := c.Exec(probeCtx, &stdout, &stderr, "ctr", "version")
			if execErr != nil {
				return execErr
			}
			if code != 0 {
				return fmt.Errorf("ctr version exited %d: %s%s", code, stdout.String(), stderr.String())
			}
			return nil
		}).WithTimeout(readyTimeout).WithPolling(time.Second).Should(Succeed())

		return c
	}

	seedBundle := func(tmpDir string, images map[string]string, platform *v1.Platform) string {
		srcRegistry := helpers.StartLocalRegistry(GinkgoT())
		imageTags := make(map[string][]string, len(images))
		for repo, tag := range images {
			helpers.SeedMultiArchImage(GinkgoT(), srcRegistry, repo, tag, []*v1.Platform{platform})
			imageTags[repo] = []string{tag}
		}

		imagesFile := filepath.Join(tmpDir, "images.yaml")
		Expect(mtgconfig.WriteSanitizedImagesConfigs(
			imagesFile,
			mtgconfig.ImagesConfig{
				srcRegistry: {Images: imageTags},
			},
		)).To(Succeed())
		helpers.CreateBundleImages(
			GinkgoT(),
			filepath.Join(tmpDir, "image-bundle.tar"),
			imagesFile,
			platform.OS+"/"+platform.Architecture,
		)
		return srcRegistry
	}

	importInNode := func(c *helpers.Container, unpack bool) (int, string) {
		args := []string{
			"/tmp/mindthegap", "import", "image-bundle",
			"--image-bundle", "/tmp/image-bundle.tar",
		}
		if unpack {
			args = append(args, "--unpack")
		}
		var outBuf, errBuf bytes.Buffer
		exitCode, err := c.Exec(context.Background(), &outBuf, &errBuf, args...)
		Expect(err).NotTo(HaveOccurred())
		_, _ = GinkgoWriter.Write(outBuf.Bytes())
		_, _ = GinkgoWriter.Write(errBuf.Bytes())
		return exitCode, outBuf.String() + errBuf.String()
	}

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

			c := startKindNode(tmpDir, opsys, arch)

			exitCode, err := c.Exec(
				context.Background(),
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
				context.Background(),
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

	DescribeTable(
		"Success with --unpack",
		func(opsys, arch string, unpack bool) {
			tmpDir := GinkgoT().TempDir()
			platform := &v1.Platform{OS: opsys, Architecture: arch}
			srcRegistry := seedBundle(tmpDir, map[string]string{"library/busybox": "1.36"}, platform)
			c := startKindNode(tmpDir, opsys, arch)

			exitCode, output := importInNode(c, unpack)
			Expect(exitCode).To(Equal(0), output)

			image := srcRegistry + "/library/busybox:1.36"
			checkExit, checkStdout, checkStderr := execInNode(
				c, "ctr", "-n", "k8s.io", "images", "check", "-q", "name=="+image,
			)
			Expect(checkExit).To(Equal(0), "%s%s", checkStdout, checkStderr)
			if unpack {
				Expect(strings.TrimSpace(checkStdout)).To(Equal(image))
			} else {
				Expect(strings.TrimSpace(checkStdout)).To(BeEmpty())
			}

			fullExit, fullStdout, fullStderr := execInNode(
				c, "ctr", "-n", "k8s.io", "images", "check", "name=="+image,
			)
			Expect(fullExit).To(Equal(0), "%s%s", fullStdout, fullStderr)
			unpacked := lastWhitespaceField(fullStdout, image)
			if unpack {
				Expect(unpacked).To(Equal("true"))
			} else {
				Expect(unpacked).To(Equal("false"))
			}

			if !unpack {
				inspectExit, inspectStdout, inspectStderr := execInNode(c, "crictl", "inspecti", "-q", image)
				Expect(inspectExit).To(Equal(0), "%s%s", inspectStdout, inspectStderr)
			}
		},
		Entry("linux/amd64 with --unpack", "linux", "amd64", true),
		Entry("linux/arm64 with --unpack", "linux", "arm64", true),
		Entry("linux/amd64 without --unpack", "linux", "amd64", false),
	)

	DescribeTable(
		"Variant image",
		func(unpack bool) {
			tmpDir := GinkgoT().TempDir()
			platform := &v1.Platform{OS: "linux", Architecture: "amd64", Variant: "v9"}
			srcRegistry := seedBundle(tmpDir, map[string]string{"library/busybox": "1.36"}, platform)
			c := startKindNode(tmpDir, "linux", "amd64")
			image := srcRegistry + "/library/busybox:1.36"

			exitCode, output := importInNode(c, unpack)
			if !unpack {
				Expect(exitCode).To(Equal(0), output)
				lsExit, lsStdout, lsStderr := execInNode(
					c, "ctr", "-n", "k8s.io", "images", "ls", "-q", "name=="+image,
				)
				Expect(lsExit).To(Equal(0), "%s%s", lsStdout, lsStderr)
				Expect(strings.TrimSpace(lsStdout)).To(Equal(image))
				return
			}

			if exitCode == 0 {
				fmt.Fprintf(GinkgoWriter, "variant image: --unpack imported the image\n")
				lsExit, lsStdout, lsStderr := execInNode(
					c, "ctr", "-n", "k8s.io", "images", "ls", "-q", "name=="+image,
				)
				Expect(lsExit).To(Equal(0), "%s%s", lsStdout, lsStderr)
				Expect(strings.TrimSpace(lsStdout)).To(Equal(image))
				return
			}
			fmt.Fprintf(GinkgoWriter, "variant image: --unpack failed: %s\n", output)
			Expect(output).To(ContainSubstring("failed to import image(s) from image archive"))
		},
		Entry("with --unpack", true),
		Entry("without --unpack", false),
	)

	It("Same digest with and without --unpack", func() {
		tmpDir := GinkgoT().TempDir()
		platform := &v1.Platform{OS: "linux", Architecture: "amd64"}
		srcRegistry := seedBundle(tmpDir, map[string]string{"library/busybox": "1.36"}, platform)
		image := srcRegistry + "/library/busybox:1.36"

		without := startKindNode(tmpDir, "linux", "amd64")
		with := startKindNode(tmpDir, "linux", "amd64")

		exitCode, output := importInNode(without, false)
		Expect(exitCode).To(Equal(0), output)
		exitCode, output = importInNode(with, true)
		Expect(exitCode).To(Equal(0), output)

		digestOf := func(c *helpers.Container) string {
			lsExit, lsStdout, lsStderr := execInNode(c, "ctr", "-n", "k8s.io", "images", "ls", "name=="+image)
			Expect(lsExit).To(Equal(0), "%s%s", lsStdout, lsStderr)
			return whitespaceField(lsStdout, image, digestColumn(lsStdout))
		}
		idOf := func(c *helpers.Container) string {
			idExit, idStdout, idStderr := execInNode(
				c, "crictl", "inspecti", "-q", "-o", "go-template",
				"--template", "{{.status.id}}", image,
			)
			Expect(idExit).To(Equal(0), "%s%s", idStdout, idStderr)
			return strings.TrimSpace(idStdout)
		}

		withoutDigest, withDigest := digestOf(without), digestOf(with)
		Expect(withoutDigest).NotTo(BeEmpty())
		Expect(withDigest).To(Equal(withoutDigest))

		withoutID, withID := idOf(without), idOf(with)
		Expect(withoutID).NotTo(BeEmpty())
		Expect(withID).To(Equal(withoutID))
	})

	Context("CLI with fake ctr", func() {
		var fakeDir string

		BeforeEach(func() {
			if runtime.GOOS != "linux" {
				Skip("CLI with fake ctr runs on linux; seeded images must match the host platform")
			}
			fakeDir = GinkgoT().TempDir()
			script := `#!/bin/sh
# One invocation per line, arguments separated by NUL, so a space inside an
# argument cannot be mistaken for another flag.
printf '%s\0' "$@" >> "$CTR_LOG"
printf '\n' >> "$CTR_LOG"
echo boom
exit "$CTR_EXIT"
`
			//nolint:gosec // fake ctr must be executable
			Expect(os.WriteFile(filepath.Join(fakeDir, "ctr"), []byte(script), 0o755)).To(Succeed())
		})

		runWithFakeCtr := func(bundle string, args []string, ctrExit int) (int, string, [][]string) {
			bin, found := artifacts.SelectBinary("mindthegap", runtime.GOOS, runtime.GOARCH)
			Expect(found).To(BeTrue())

			logFile := filepath.Join(GinkgoT().TempDir(), "ctr.log")
			cmdArgs := append([]string{"import", "image-bundle", "--image-bundle", bundle}, args...)
			cmd := exec.Command(bin.Path, cmdArgs...)
			cmd.Env = append(
				os.Environ(),
				"PATH="+fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"CTR_LOG="+logFile,
				fmt.Sprintf("CTR_EXIT=%d", ctrExit),
			)
			raw, err := cmd.CombinedOutput()
			exitCode := 0
			if err != nil {
				var exitErr *exec.ExitError
				Expect(errors.As(err, &exitErr)).To(BeTrue(), "running mindthegap: %v", err)
				exitCode = exitErr.ExitCode()
			}
			output := ansiEscape.ReplaceAllString(string(raw), "")

			logged, readErr := os.ReadFile(logFile)
			if errors.Is(readErr, os.ErrNotExist) {
				return exitCode, output, nil
			}
			Expect(readErr).NotTo(HaveOccurred())
			return exitCode, output, parseCtrLog(logged)
		}

		hostPlatform := runtime.GOOS + "/" + runtime.GOARCH
		unpackArgs := []string{
			"-n", "k8s.io", "images", "import", "--platform=" + hostPlatform, "--digests",
		}
		defaultArgs := []string{
			"-n", "k8s.io", "images", "import", "--no-unpack", "--all-platforms", "--digests",
		}

		DescribeTable(
			"fake ctr",
			func(args []string, ctrExit, wantExit, wantCalls int, wantArgs []string, wantLines [][]string) {
				tmpDir := GinkgoT().TempDir()
				platform := &v1.Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH}
				seedBundle(tmpDir, map[string]string{
					"library/busybox": "1.36",
					"library/alpine":  "3.20",
				}, platform)
				exitCode, output, calls := runWithFakeCtr(
					filepath.Join(tmpDir, "image-bundle.tar"), args, ctrExit,
				)
				Expect(exitCode).To(Equal(wantExit), output)
				Expect(calls).To(HaveLen(wantCalls), "calls: %v\n%s", calls, output)
				for _, call := range calls {
					expectCtrInvocation(call, wantArgs)
				}
				for _, group := range wantLines {
					found := false
					for _, line := range strings.Split(output, "\n") {
						ok := true
						for _, s := range group {
							if !strings.Contains(line, s) {
								ok = false
								break
							}
						}
						if ok {
							found = true
							break
						}
					}
					Expect(found).To(BeTrue(), "output missing a line containing %v\n%s", group, output)
				}
			},
			Entry(
				"--unpack=false keeps today's command line",
				[]string{"--unpack=false"},
				0, 0, 2,
				defaultArgs,
				[][]string(nil),
			),
			Entry(
				"--unpack passes the image platform",
				[]string{"--unpack"},
				0, 0, 2,
				unpackArgs,
				[][]string(nil),
			),
			Entry(
				"--unpack fails fast",
				[]string{"--unpack"},
				1, 1, 1,
				unpackArgs,
				[][]string{
					{"WRN", "boom"},
					{"✗", "Importing 127.0.0.1:"},
					{"failed to import image(s) from image archive"},
				},
			),
		)

		It("--unpack forwards the config variant", func() {
			tmpDir := GinkgoT().TempDir()
			platform := &v1.Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH, Variant: "v9"}
			seedBundle(tmpDir, map[string]string{"library/busybox": "1.36"}, platform)
			exitCode, output, calls := runWithFakeCtr(
				filepath.Join(tmpDir, "image-bundle.tar"), []string{"--unpack"}, 0,
			)
			Expect(exitCode).To(Equal(0), output)
			Expect(calls).To(HaveLen(1), output)
			expectCtrInvocation(calls[0], []string{
				"-n", "k8s.io", "images", "import",
				"--platform=" + hostPlatform + "/v9",
				"--digests",
			})
		})

		It("--unpack rejects a config without architecture", func() {
			exitCode, output, calls := runWithFakeCtr(bundleWithEmptyArchitecture(), []string{"--unpack"}, 0)
			Expect(exitCode).To(Equal(1), output)
			Expect(output).To(ContainSubstring("failed to determine platform of image"))
			Expect(output).To(ContainSubstring("image config does not declare os and architecture"))
			Expect(calls).To(BeEmpty())
		})

		It("default path still imports a config without architecture", func() {
			exitCode, output, calls := runWithFakeCtr(bundleWithEmptyArchitecture(), nil, 0)
			Expect(exitCode).To(Equal(0), output)
			Expect(calls).To(HaveLen(1), output)
			expectCtrInvocation(calls[0], defaultArgs)
		})
	})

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
})

// parseCtrLog reads the fake ctr log: one invocation per line, NUL-separated args.
func parseCtrLog(logged []byte) [][]string {
	text := strings.TrimSuffix(string(logged), "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	calls := make([][]string, 0, len(lines))
	for _, line := range lines {
		parts := strings.Split(line, "\x00")
		if len(parts) > 0 && parts[len(parts)-1] == "" {
			parts = parts[:len(parts)-1]
		}
		calls = append(calls, parts)
	}
	return calls
}

// expectCtrInvocation compares a ctr argv to wantFixed plus the archive path.
// Only the archive path's directory may vary; the file name is docker-archive.tar.
func expectCtrInvocation(got, wantFixed []string) {
	Expect(got).To(HaveLen(len(wantFixed)+1), "got %v", got)
	Expect(got[:len(wantFixed)]).To(Equal(wantFixed))
	archivePath := got[len(got)-1]
	Expect(filepath.IsAbs(archivePath)).To(BeTrue(), archivePath)
	Expect(filepath.Base(archivePath)).To(Equal("docker-archive.tar"))
}

// execInNode runs a command in the kind-node container.
// ctr prints its table on stdout; stderr is returned separately so a warning
// cannot be parsed as a column.
func execInNode(c *helpers.Container, args ...string) (int, string, string) {
	var outBuf, errBuf bytes.Buffer
	exitCode, err := c.Exec(context.Background(), &outBuf, &errBuf, args...)
	Expect(err).NotTo(HaveOccurred())
	return exitCode, outBuf.String(), errBuf.String()
}

func rowStartingWith(output, prefix string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func lastWhitespaceField(output, prefix string) string {
	line := rowStartingWith(output, prefix)
	Expect(line).NotTo(BeEmpty(), "no line starting with %q in:\n%s", prefix, output)
	fields := strings.Fields(line)
	Expect(fields).NotTo(BeEmpty())
	return fields[len(fields)-1]
}

func whitespaceField(output, prefix string, idx int) string {
	line := rowStartingWith(output, prefix)
	Expect(line).NotTo(BeEmpty(), "no line starting with %q in:\n%s", prefix, output)
	fields := strings.Fields(line)
	Expect(len(fields)).To(BeNumerically(">", idx), "line %q", line)
	return fields[idx]
}

// digestColumn is the DIGEST index in `ctr images ls`. The documented columns are
// REF TYPE DIGEST SIZE PLATFORMS LABELS, so the default is the third field. A header
// line wins when ctr's layout differs.
func digestColumn(output string) int {
	col := 2
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		for i, field := range fields {
			if field == "DIGEST" {
				return i
			}
		}
	}
	return col
}

func bundleWithEmptyArchitecture() string {
	tmpDir := GinkgoT().TempDir()
	img, err := random.Image(64, 1)
	Expect(err).NotTo(HaveOccurred())
	cfg, err := img.ConfigFile()
	Expect(err).NotTo(HaveOccurred())
	cfg.OS = runtime.GOOS
	cfg.Architecture = ""
	img, err = mutate.ConfigFile(img, cfg)
	Expect(err).NotTo(HaveOccurred())

	platform := v1.Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH}
	idx := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{
		Add:        img,
		Descriptor: v1.Descriptor{Platform: &platform},
	})

	srcRegistry := helpers.StartLocalRegistry(GinkgoT())
	ref, err := name.ParseReference(srcRegistry+"/library/noarch:1.0", name.StrictValidation)
	Expect(err).NotTo(HaveOccurred())
	Expect(remote.WriteIndex(ref, idx)).To(Succeed())

	imagesFile := filepath.Join(tmpDir, "images.yaml")
	Expect(mtgconfig.WriteSanitizedImagesConfigs(
		imagesFile,
		mtgconfig.ImagesConfig{
			srcRegistry: {Images: map[string][]string{"library/noarch": {"1.0"}}},
		},
	)).To(Succeed())
	bundle := filepath.Join(tmpDir, "image-bundle.tar")
	helpers.CreateBundleImages(GinkgoT(), bundle, imagesFile, runtime.GOOS+"/"+runtime.GOARCH)
	return bundle
}
