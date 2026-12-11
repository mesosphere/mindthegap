<!--
 Copyright 2021 D2iQ, Inc. All rights reserved.
 SPDX-License-Identifier: Apache-2.0
-->

# import image-bundle: add opt-in `--unpack` flag so imported images are unpacked in containerd

Type: feature

## Problem

`mindthegap import image-bundle` always runs
`ctr -n <namespace> images import --no-unpack --all-platforms --digests <archive>`
(`containerd/ctr.go`, `ImportImageArchive`), and nothing turns `--no-unpack` off. Since containerd 2.0,
`ctr images check -q` lists only images that are complete and unpacked. An image imported by mindthegap therefore
stays out of that list until something runs it. Operators and tooling that run `ctr images check -q` to confirm an
air-gapped import worked on containerd 1.7 and fail on containerd 2.x. The ticket reproduces this on containerd 2.2.1
with mindthegap v1.24.0 and v1.26.3.

## Decisions

These were decided by a person on the spec's pull request (#1127):

- No backport. The change goes to `main` only.
- `--unpack` supports containerd 2.x only. containerd 1.x is not supported with `--unpack` (R12).
- Changing the signature of `containerd.ImportImageArchive` is accepted. No compatibility shim is needed.
- Ownership of the ticket has been set.

## Required behaviour

- R1. `mindthegap import image-bundle` accepts a boolean flag `--unpack`. Its default is `false`.
- R2. With `--unpack` (or `--unpack=true`), each `ctr images import` call mindthegap makes has exactly the arguments
  `-n <containerd-namespace> images import --platform=<image-platform> --digests <archive>`, in that order.
  `--platform` and its value are a single argument. `--no-unpack` and `--all-platforms` are both left out.
    - `<image-platform>` is the platform in the config of the one image the archive holds, which is the image
      mindthegap selected: `<os>/<architecture>`, followed by `/<variant>` when the config sets a variant.
    - `--all-platforms` is left out because containerd 2.0.0 and 2.0.1 fail an unpacking import that has it, with
      `no unpack platforms defined` (containerd#11228, fixed in 2.0.2).
    - `--platform` names the image's own platform. For images whose platform is containerd's default platform (the
      supported case, R8), the import filter and the unpacker both match it. For other images it makes the outcome a
      `ctr` success or a `ctr` error, never a silent skip (R8).
- R3. Without `--unpack`, or with `--unpack=false`, the `ctr` command line is exactly what it is today:
  `-n <containerd-namespace> images import --no-unpack --all-platforms --digests <archive>`. The default path also does
  no new work: it does not read the image config to derive a platform, so it cannot fail in a way it does not fail
  today.
- R4. On containerd 2.x, with containerd's default snapshotter and unpack configuration, once
  `import image-bundle --unpack` succeeds, every imported image that has at least one layer and matches the host's
  default platform is listed by `ctr -n <namespace> images check -q name==<image>`.
  `ctr -n <namespace> images check name==<image>` also reports `UNPACKED` `true` for it. Nothing is promised about
  `images check` for images with no layers, or for images whose platform (including variant) is not the host default.
- R5. Without `--unpack`, mindthegap does not create unpacked snapshots for the images it imports. This is today's
  behaviour, kept on purpose. On a containerd 2.x with no snapshot yet for an image's layer chain,
  `ctr -n <namespace> images check -q name==<image>` therefore prints nothing after the import, and `ctr images check`
  reports `UNPACKED` `false`. If the same layer chain was already unpacked, for example because an earlier import used
  `--unpack` or the image was run, containerd may still list it. mindthegap does not remove existing snapshots.
- R6. If `ctr` exits non-zero during an `--unpack` import, including when the unpack step fails (for example, the
  snapshotter is unavailable), the command handles it as it handles any `ctr` failure today:
    - it prints the `ctr` output through `out.Warn` and marks the operation failed;
    - it returns the error `failed to import image(s) from image archive: <ctr error>`, which the root command prints
      before the process exits with status 1 (`cmd/mindthegap/root/root.go`, `Execute`);
    - it does not start a `ctr` process for any remaining image.

  Nothing is rolled back: images imported before the failure stay imported.
- R7. `--unpack` applies to every image in every bundle passed through `--image-bundle`, globs included. It works
  with any `--containerd-namespace`.
- R8. Supported images are those whose config declares `os` and `architecture`, and whose config platform, variant
  included, matches containerd's default platform on the host. For a supported image, `--unpack` does not change
  whether it is imported, or the image name and digest recorded in containerd. This is verified only on the containerd
  shipped in `ghcr.io/nutanix-cloud-native/kind-node:v1.37.4`; it is expected on other 2.x releases but not tested
  there. Two kinds of image are not supported:
    - Images whose config platform does not match containerd's default platform, for example an `amd64` image with a
      variant the host does not report. With `--unpack` the result depends on the containerd version. On stock
      containerd 2.0, the transfer service's unpacker only accepts the host default platform, so `ctr` fails. Newer
      releases may import and unpack the image. The only promise is that mindthegap never exits 0 without having
      imported the image: either `ctr` succeeds, or the command fails as R6 describes, which stops the import part way
      through the bundle. Such images are imported exactly as today without `--unpack`.
    - Images rejected under R11. They are not imported with `--unpack`, and the command fails.
- R9. `mindthegap import image-bundle --help` lists `--unpack` with the help text
  `Unpack images into containerd's default snapshotter after import (default: ctr's --no-unpack)`. pflag does not
  print `(default false)` for boolean flags, so the help is not expected to show the default.
- R10. In the README's "Importing an image bundle into containerd" section, the usage block lists `[--unpack]`.
  The prose says each of the following:
    - what the flag does, and that containerd 2.x's `ctr images check -q` needs it before it reports imported images;
    - that images are unpacked into containerd's default snapshotter, which mindthegap does not let the user choose;
    - that `--unpack` is supported on containerd 2.x only;
    - that `--unpack` is supported only for images whose config declares an OS and architecture matching containerd's
      default platform. Any other image can make the import fail part way through the bundle, with the images before
      it already imported, where the same bundle imports in full without the flag;
    - that leaving the flag out keeps the previous behaviour.
- R11. With `--unpack`, mindthegap does not run `ctr` for an image in any of these cases:
    - its config cannot be read;
    - its config's `os` or `architecture` is empty;
    - its `os`, `architecture` or `variant` contains any character outside `[A-Za-z0-9._-]`.

  The operation fails with `failed to determine platform of image <dest image>: <reason>`, where `<reason>` is
  `image config does not declare os and architecture` for the empty case. The command exits non-zero (fail-fast, as
  R6). mindthegap never fills in a missing `os` or `architecture`. containerd takes the descriptor platform from the
  image config, which mindthegap writes unchanged, so a filled-in value would not match it. An empty `variant` is left
  out of `--platform`. Without `--unpack` none of these checks run, and such images are imported exactly as today.
- R12. `--unpack` is supported on containerd 2.x only. mindthegap does not check the containerd version. On
  containerd 1.x, the behaviour of `--unpack` is not promised and not tested. The default path behaves as today on
  every containerd version.

Edge cases and decisions:

- Empty or invalid bundles: nothing changes. The existing validation errors (no matching files, no bundle
  configuration, compressed tarball) happen before any `ctr` call, whatever `--unpack` is set to.
- Concurrent use: nothing changes. Images are still imported one at a time, one `ctr` process per image. `--unpack`
  adds no shared state.
- Snapshotter: mindthegap neither chooses nor exposes one. On containerd 2.x, which snapshotter an import unpacks into
  is set by the containerd server's configuration (the transfer service's unpack configuration). A client-side
  `CONTAINERD_SNAPSHOTTER` alone does not change it, so mindthegap does not document it as an override. The only setup
  supported and tested is the default snapshotter (`overlayfs`) with the default unpack configuration. No
  `--snapshotter` flag is added.
- Platforms:
    - `image_bundle.go` writes one single-image docker archive per image (`tarball.MultiWriteToFile` with one tag).
    - The image is the one that
      `remote.Image(..., remote.WithPlatform(v1.Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH}))` selects.
      go-containerregistry matches any variant when the requested variant is empty, so the selected image can carry a
      variant (for example `linux/amd64/v3`) that `ctr`'s default platform does not match. `create bundle --platform`
      keeps such entries for the same reason (`images/manifest.go`, `satisfiesPlatforms`, which uses
      `v1.Platform.Satisfies`).
    - Today `--all-platforms` hides this. With `--unpack`, such images are unsupported. They either import or fail
      loudly, depending on the containerd version (R8).
    - Supporting them on containerd 2.0 would need server-side unpack configuration, which is out of scope.

## Acceptance criteria

- AC-1. `import image-bundle` accepts `--unpack`, and `--help` lists `--unpack` with the R9 help text. Leaving the
  flag out behaves as `--unpack=false`.

  Verification:

    - The e2e entries in AC-4 run the built binary with `--unpack` and assert exit code 0.
    - The unit case "no unpack" (AC-3) and the e2e "without --unpack" entry (AC-5) show the default, and AC-10 shows
      that `--unpack=false` gives the default command line.
    - A reviewer runs `mindthegap import image-bundle --help` on the built binary and checks the flag line.
- AC-2. With an unpack platform, `ImportImageArchive` runs `ctr` with exactly
  `-n <ns> images import --platform=<platform> --digests <archive>`, with no `--no-unpack` and no `--all-platforms`,
  for platforms with and without a variant.

  Verification: the unit test `containerd/ctr_test.go`, cases "unpack" and "unpack with variant", described in the
  Plan.
- AC-3. Without `--unpack`, `ImportImageArchive` runs `ctr` with exactly
  `-n <ns> images import --no-unpack --all-platforms --digests <archive>`.

  Verification: the unit test `containerd/ctr_test.go`, case "no unpack". The e2e "without --unpack" entry (AC-5) and
  the CLI spec (AC-10) also check it.
- AC-4. On the kind-node container `ghcr.io/nutanix-cloud-native/kind-node:v1.37.4` (containerd 2.x, default
  snapshotter), `mindthegap import image-bundle --unpack --image-bundle <bundle>` exits 0 for a bundle holding one
  seeded image with one layer and no variant. Afterwards:
    - `ctr -n k8s.io images check -q name==<image>` exits 0 and prints exactly `<image>`;
    - the row for `<image>` in `ctr -n k8s.io images check name==<image>` has `true` as its last column (`UNPACKED`).

  Both hold for linux/amd64 and for linux/arm64.

  Verification: the new e2e table `Success with --unpack` in `test/e2e/imagebundle/import_bundle_test.go`, entries
  "linux/amd64 with --unpack" and "linux/arm64 with --unpack".
- AC-5. In a freshly started kind-node container, with a seeded image whose layers have never been in that
  containerd, `mindthegap import image-bundle --image-bundle <bundle>` without `--unpack` exits 0. Afterwards:
    - `ctr -n k8s.io images check -q name==<image>` prints nothing;
    - the row in `ctr -n k8s.io images check name==<image>` has `false` as its last column;
    - `crictl inspecti` still finds the image.

  Verification: the same e2e table, entry "linux/amd64 without --unpack". Each entry starts its own container with its
  own anonymous `/var/lib/containerd` volume and seeds a new random image, so the state is fresh.
- AC-6. Each e2e spec that runs in the kind-node container asserts that the container's containerd reports major
  version 2, so the kind-node assertions cannot pass against containerd 1.x by accident.

  Verification: a step in the shared container setup of `import_bundle_test.go` runs `containerd --version` in the
  container and asserts the output matches the regular expression `\bv2\.`. The test fails if the image ever ships
  containerd 1.x.
- AC-7. The kind-node e2e matrix runs on `ghcr.io/nutanix-cloud-native/kind-node:v1.37.4` only, with the nine entries
  listed in the Plan, and nothing is skipped or moved to another image:
    - the existing `Success` table: FIPS linux/amd64, CAPA linux/amd64 and CAPA linux/arm64, with their existing
      expected digests;
    - `Success with --unpack`: three entries;
    - `Variant image`: two entries;
    - `Same digest with and without --unpack`: one spec.

  When the `CI` environment variable is set, an inaccessible Docker daemon fails these specs instead of skipping
  them.

  Verification: the CI run of `devbox run -- task test:e2e` shows all nine passed and none skipped.
  `import_bundle_test.go` contains no other kind-node image reference. Running the suite with `CI=true` and
  `DOCKER_HOST=unix:///nonexistent` fails, and running it without `CI` skips. The reviewer can check the CI case once
  locally.
- AC-8. The README documents `--unpack` as R10 describes.

  Verification: reviewer reads `README.md`.
- AC-9. When `ctr` fails on the first image of a bundle that holds two images, the built
  `mindthegap import image-bundle --unpack` binary:
    - exits with status 1;
    - writes, in its combined stdout and stderr after ANSI escape sequences are stripped:
        - a line containing both `WRN` and `boom`. `boom` is the `ctr` output, printed through `out.Warn`. It is the
          only way `boom` can reach the output, because `ctr`'s output is captured and never streamed;
        - a line containing both `✗` and `Importing 127.0.0.1:`, which is the failed operation
          (`EndOperationWithStatus(output.Failure())`);
        - the error `failed to import image(s) from image archive`.
    - runs `ctr` exactly once, with `--platform=<GOOS>/<GOARCH>` and with no `--no-unpack` and no `--all-platforms`.

  `WRN` and `✗` are the markers `dkp-cli-runtime/core` v0.7.4 uses, as the reviewer reported. They were not checked
  against the library source here.

  Verification: the new e2e table `CLI with fake ctr` in `import_bundle_test.go`, entry "--unpack fails fast",
  described in the Plan.
- AC-10. The built binary with `--unpack=false`, with a fake `ctr` that succeeds and a bundle that holds two images,
  exits 0 and runs `ctr` exactly twice. Each time the arguments are
  `-n k8s.io images import --no-unpack --all-platforms --digests <path>`. The built binary with `--unpack` under the
  same conditions exits 0 and runs `ctr` twice, each time with
  `-n k8s.io images import --platform=<GOOS>/<GOARCH> --digests <path>`.

  Verification: the same `CLI with fake ctr` table, entries "--unpack=false keeps today's command line" and
  "--unpack passes the image platform".
- AC-11. Take a bundle whose only image for the host OS and architecture carries a variant `ctr`'s default platform
  does not match, seeded as `linux/amd64/v9`:
    - without `--unpack`, the import exits 0 and `ctr -n k8s.io images ls -q name==<image>` prints `<image>`;
    - with `--unpack`, the import either exits 0 and the image is listed the same way, or exits non-zero with
      `failed to import image(s) from image archive` in its output. Exiting 0 without the image is a failure.

  This checks the narrowed promise in R8, not support for variant images.

  Verification: the new e2e table `Variant image` in `import_bundle_test.go`, entries "with --unpack" and
  "without --unpack".
- AC-12. With `--unpack`, a bundle whose index advertises the host platform but whose image config has an empty
  `architecture` makes the command exit 1, with `failed to determine platform of image` and
  `image config does not declare os and architecture` in its output, and `ctr` is never run. Without `--unpack`, the
  same bundle reaches `ctr` with today's arguments.

  Verification: the specs "--unpack rejects a config without architecture" and
  "default path still imports a config without architecture" in the `CLI with fake ctr` group, described in the Plan.
- AC-13. With `--unpack`, the built binary forwards the config's variant to `ctr`. For a host-platform image seeded
  with variant `v9`, `ctr` runs once with arguments starting
  `-n k8s.io images import --platform=<GOOS>/<GOARCH>/v9 --digests`, followed by a space and the archive path.

  Verification: the spec "--unpack forwards the config variant" in the `CLI with fake ctr` group.
- AC-14. For the same bundle, imported into two fresh kind-node containers, once with `--unpack` and once without,
  containerd records the same image target digest and the same image ID.

  Verification: the e2e spec `Same digest with and without --unpack` in `import_bundle_test.go`. It compares the
  `DIGEST` column of `ctr -n k8s.io images ls name==<image>` and `crictl inspecti` `.status.id` between the two
  containers.

## Exclusions

- The default stays `--no-unpack`. Unpacking by default would add work and disk use on every existing install.
- No backport to the v1.24 or v1.26 lines (Decisions).
- No support for `--unpack` on containerd 1.x (R12, Decisions).
- No `--snapshotter` flag and no user-facing `--platform` flag on `import image-bundle`. The `--platform` passed to
  `ctr` is derived from each image, never from the user. Non-default snapshotters and non-default containerd unpack
  configuration are neither supported nor tested.
- The default path keeps `--no-unpack --all-platforms --digests` exactly. The `--unpack` path uses
  `--platform=<image-platform> --digests` (R2).
- mindthegap's image selection (`remote.WithPlatform` with OS and architecture only) does not change, so it still
  accepts any variant.
- No promise about `ctr images check` for images whose platform is not the host default (R4).
- No rollback or cleanup after a partial import or a failed unpack. Today's fail-fast behaviour stays.
- mindthegap does not remove existing unpacked snapshots when importing without `--unpack` (R5).
- No other command calls `ctr`. `ImportImageArchive` has one caller,
  `cmd/mindthegap/importcmd/imagebundle/image_bundle.go`. `import` has only the `image-bundle` subcommand.
- `test/e2e/imagebundle/testdata/create-success-large-images.yaml` lists `mesosphere/kind-node` as an image to
  bundle. That is bundle content, not a container the tests run, so it does not change.
- The unused `type CtrOption func() string` in `containerd/ctr.go` is left alone. It is unrelated dead code, and
  removing it belongs in another change.
- No changes to `push`, `create`, `serve` or the bundle format.

## Compatibility

- CLI: the change is additive. The new flag defaults to the current behaviour, so existing invocations and scripts
  behave exactly as before. Under the constitution's SemVer rule this is a minor-version feature (`feat:`) with no
  deprecation.
- Mixed versions: an older mindthegap given `--unpack` fails with cobra's `unknown flag: --unpack`. Scripts that pass
  the flag need the release that contains this change.
- containerd:
    - Without `--unpack`, behaviour is the same on every containerd version.
    - With `--unpack`, only containerd 2.x is supported (R12). The e2e on kind-node v1.37.4 tests it.
    - The `--unpack` command line leaves out `--all-platforms` and sets `--platform`, so it avoids the reported
      containerd 2.0.0/2.0.1 failure. Neither version is tested.
    - With `--unpack`, only supported images (R8: the config declares `os` and `architecture`, and its platform
      matches containerd's default) are promised to import as they do without the flag. This is verified only on
      kind-node v1.37.4's containerd. Unsupported images fail loudly or import, depending on the containerd version,
      and on stock 2.0 they fail.
- Go API: `containerd.ImportImageArchive` gains a trailing `unpackPlatform string` parameter. Its only caller in this
  repository is updated. The break for any outside Go importer was accepted (Decisions), and the constitution treats
  `containerd/` as internal to the CLI (principle I).
- Bundles: the format does not change, and bundles built by any version import the same way.

## Security

- Product:
    - The flag is a boolean. The new `ctr` argument is built from bundle content (the image config's `os`,
      `architecture` and `variant`), and bundle content is untrusted input. R11 limits each part to `[A-Za-z0-9._-]`
      and rejects the image otherwise. The value is passed as a single `--platform=<value>` argument through
      `exec.CommandContext` with no shell, so it can neither inject a separate flag nor reach a shell.
    - Authentication, authorisation and data exposure do not change.
    - Unpacking writes image layers to the containerd snapshotter. The same thing already happens on first run of each
      image, so nothing new is exposed.
- Tests only:
    - The e2e kind-node container becomes privileged (see Plan), as kind runs this image. It runs only in CI and on
      developer machines during `task test:e2e`, and is removed with its volumes afterwards (`Container.Stop` uses
      `Force: true, RemoveVolumes: true`).
    - The fake-`ctr` specs set `PATH` only in the environment of the child process they start, not in the test
      process.

## Plan

### mesosphere/mindthegap (`repos/mindthegap`)

Summary: plumb a new `--unpack` boolean from the `image-bundle` command to `containerd.ImportImageArchive` as a
platform string. The platform is derived from each selected image's config and validated. When it is set,
`ImportImageArchive` runs `ctr images import --platform=<p> --digests <archive>`; when it is empty, it runs today's
command. The tests are:

- a unit test that captures the `ctr` arguments through a fake `ctr` on `PATH`;
- kind-node v1.37.4 e2e specs for unpack, the default, a variant image, and digest equality;
- moving the existing import e2e onto that image, and failing instead of skipping in CI when Docker is missing;
- a binary-level e2e group with a fake `ctr`.

The README documents the flag. All work is on `main`, which is after v1.26.4 (HEAD `985908e`). No backport
(Decisions).

Precondition, before writing the e2e changes: confirm that `ghcr.io/nutanix-cloud-native/kind-node:v1.37.4`
publishes both `linux/amd64` and `linux/arm64`, with
`docker buildx imagetools inspect ghcr.io/nutanix-cloud-native/kind-node:v1.37.4`. Record the result in the PR
description. If either platform is missing, do not drop entries and do not keep any entry on the old image. Stop and
raise it on the ticket (see Unknowns). The e2e also fails by itself in that case, because
`StartContainerWithPlatform` pulls the image with an explicit platform and returns an error.

Changes:

1. `containerd/ctr.go`, `ImportImageArchive`:
    - Change the signature to
      `func ImportImageArchive(ctx context.Context, archivePath, containerdNamespace, unpackPlatform string)`,
      still returning `([]byte, error)`. Add a doc comment: an empty `unpackPlatform` imports without unpacking
      (today's behaviour), and a non-empty one unpacks for that platform.
    - Build the `ctr` arguments as `-n <containerdNamespace> images import`. If `unpackPlatform == ""`, add
      `--no-unpack --all-platforms`; otherwise add `--platform=` + `unpackPlatform`. Then add
      `--digests <archivePath>`. When `unpackPlatform` is empty the order is exactly today's. Return values and error
      wrapping (`failed to import image(s) from image archive: %w`) stay the same. This function does not validate the
      platform; the caller does (change 2).
2. `cmd/mindthegap/importcmd/imagebundle/image_bundle.go`, `NewCommand`:
    - Add `unpack bool` to the `var (...)` block next to `imageBundleFiles` and `containerdNamespace`.
    - Register `cmd.Flags().BoolVar(&unpack, "unpack", false, "<R9 help text>")` after the `--containerd-namespace`
      flag, with the help text exactly as R9 gives it.
    - In the import loop, after `remote.Image(...)` returns `v1Image` and before the archive is written, add the
      following, only when `unpack` is true:
        1. Call `v1Image.ConfigFile()`.
        2. Take `cfg.OS`, `cfg.Architecture` and `cfg.Variant`. If `cfg.OS` or `cfg.Architecture` is empty, fail with
           the reason `image config does not declare os and architecture`. Do not substitute `runtime.GOOS` or
           `runtime.GOARCH`.
        3. Check each non-empty part against the regular expression `^[A-Za-z0-9._-]+$`. Compile it once as a
           package-level `var`.
        4. Join the parts with `/`, leaving out an empty variant.

      On a config error, an empty `os` or `architecture`, or a part that does not match, call
      `out.EndOperationWithStatus(output.Failure())` and return
      `fmt.Errorf("failed to determine platform of image %s: %w", destImageName, err)`. For a mismatch, use an error
      such as `invalid platform component %q in image config`. When `unpack` is false, leave `unpackPlatform` as `""`
      and do none of this work.
    - Pass `unpackPlatform` as the new last argument of the
      `containerd.ImportImageArchive(context.TODO(), exportTarball, containerdNamespace)` call, which is the only call
      site. Nothing else changes in the loop: error handling (`out.Warn(string(ctrOutput))`,
      `EndOperationWithStatus(output.Failure())`, `return err`) and the `out.V(4).Info(string(ctrOutput))` logging
      stay as they are.
3. `README.md`, section "Importing an image bundle into containerd":
    - Add `[--unpack]` to the usage block, on its own line after `[--containerd-namespace ...]`.
    - Add a short paragraph that covers every point in R10: what the flag does and why containerd 2.x needs it; the
      default snapshotter, not selectable; containerd 2.x only; supported only for images whose config declares an OS
      and architecture matching containerd's default platform, where any other image can stop the import part way
      through, with earlier images already imported; and that leaving the flag out keeps the previous behaviour. Do
      not mention `CONTAINERD_SNAPSHOTTER`.
4. `test/e2e/helpers/docker.go`:
    - Change
      `func (d *Docker) StartContainerWithPlatform(ctx context.Context, cfg container.Config, platform *specs.Platform)`
      to take `hostCfg container.HostConfig` between `cfg` and `platform`, and pass `&hostCfg` as `HostConfig` in
      `ContainerCreate` instead of `&container.HostConfig{}`.
    - Update `StartContainer` to pass `container.HostConfig{}`, which keeps its current behaviour. The only other
      caller is `import_bundle_test.go`.

Interface contracts that change:

- `containerd.ImportImageArchive(ctx, archivePath, containerdNamespace, unpackPlatform string) ([]byte, error)`.
  Output and errors stay the same.
    - With `unpackPlatform == ""` the `ctr` argv is
      `["-n", ns, "images", "import", "--no-unpack", "--all-platforms", "--digests", archivePath]`.
    - Otherwise it is `["-n", ns, "images", "import", "--platform=" + unpackPlatform, "--digests", archivePath]`.
- CLI: `mindthegap import image-bundle [--unpack]`, bool, default `false`.
- e2e helper: `(*Docker).StartContainerWithPlatform(ctx, cfg, hostCfg, platform)` gains a `container.HostConfig`
  argument (value, not pointer).

Tests to add or change:

1. New unit test file `containerd/ctr_test.go` (package `containerd`, SPDX header, standard `testing` with
   `github.com/stretchr/testify/require`, as in `cmd/mindthegap/utils/glob_test.go`). Do not call `t.Parallel()`,
   because `t.Setenv` panics in parallel tests.
    - Table cases: "no unpack" (`""`), "unpack" (`"linux/amd64"`) and "unpack with variant" (`"linux/amd64/v3"`).
    - In each case, write an executable shell script named `ctr` into `t.TempDir()`. The script prints its arguments
      one per line (`printf '%s\n' "$@"`). Prepend that directory to `PATH` with
      `t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))`. Call
      `ImportImageArchive(context.Background(), "/tmp/archive.tar", "k8s.io", unpackPlatform)`. Parse the output as
      `strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")`; the `TrimSuffix` stops the final newline from
      producing an empty last element. Assert the result equals the exact argv from the contract above.
    - Add an error case: a fake `ctr` that runs `echo boom; exit 1`. Assert that the error message contains
      `failed to import image(s) from image archive` and that the output is `boom\n`.
    - Skip with `t.Skip` when `runtime.GOOS == "windows"`. CI runs unit tests only on Linux (`checks.yml`, job
      running `task test:unit`). `checks-macos.yml` only builds and smoke-tests the binary. The test also runs on
      macOS developer machines.
    - Covers AC-2 and AC-3.
2. `test/e2e/imagebundle/import_bundle_test.go`, kind-node container specs:
    - Add a file-level constant `kindNodeImage = "ghcr.io/nutanix-cloud-native/kind-node:v1.37.4"` and replace the
      literal `"ghcr.io/mesosphere/kind-node:v1.32.3"` with it (AC-7).
    - Move the container setup out of the existing `Success` table body into a closure inside the `Describe`, for
      example `startKindNode(tmpDir, opsys, arch string) *helpers.Container`. The closure does what the table body
      does today: copy the `mindthegap` binary for `opsys/arch` from `artifacts.SelectBinary`, archive `tmpDir` with
      `archive.ArchiveDirectory`, call `helpers.NewDockerClient`, start the container, `DeferCleanup(c.Stop, ctx)`,
      and `CopyTo(ctx, "/tmp", f)`.
        - On `helpers.ErrDockerDaemonNotAccessible`, call `Fail(...)` when `os.Getenv("CI") != ""`, and `Skip(...)`
          as today otherwise. GitHub Actions sets `CI=true`, and `tasks/test.yaml` already reads `.CI`. This stops CI
          from passing without running the kind-node specs, because `--fail-on-pending` does not fail skipped specs
          (AC-7).
        - Start the container with
          `container.Config{Image: kindNodeImage, Entrypoint: strslice.StrSlice{"containerd"}, Volumes: ...}`, where
          `Volumes` is `map[string]struct{}{"/var/lib/containerd": {}}`, with `container.HostConfig{Privileged: true}`
          and with `&specs.Platform{OS: opsys, Architecture: arch}`. This is how kind runs the image: privileged, with
          containerd's state on a Docker volume instead of the container's overlay rootfs. Unpacking needs both,
          because the overlayfs snapshotter has to mount, and overlayfs cannot use an upper directory on overlayfs.
          Do not mount tmpfs on `/tmp`, because the test copies the bundle and binary there. Do not change
          containerd's configuration, so the default snapshotter and unpack configuration are what is tested.
        - After starting the container, run `containerd --version` in it (`c.Exec`), assert exit code 0, and assert
          with Gomega's `MatchRegexp` that the combined output matches the regular expression `\bv2\.` (AC-6).
    - Rewrite the existing `Success` table body to use the closure. Its import command, `crictl inspecti` assertion,
      entries and digests do not change (AC-7).
    - Add a local helper closure `seedBundle(tmpDir string, images map[string]string, platform *v1.Platform)`, which
      returns the registry address. `images` maps repository to tag. It is used by every new spec except the AC-12
      fixture.
        1. Start one `helpers.StartLocalRegistry(GinkgoT())`.
        2. Call `helpers.SeedMultiArchImage(GinkgoT(), registry, repo, tag, []*v1.Platform{platform})` for each
           entry. `random.Image(64, 1)` gives one layer, which is a valid tar stream.
        3. Write one images file with `mtgconfig.WriteSanitizedImagesConfigs`, as `push_bundle_test.go` does.
        4. Call `helpers.CreateBundleImages(GinkgoT(), bundle, imagesFile, platform.OS+"/"+platform.Architecture)`,
           where `bundle` is `filepath.Join(tmpDir, "image-bundle.tar")`.

      This is the #1124 pattern: no Docker Hub pulls and no hardcoded digests. The layer is random per run, so no
      containerd has seen it before.
    - Add `DescribeTable("Success with --unpack", func(opsys, arch string, unpack bool), ...)` in the same `Describe`
      (which is already `Label("import")` and `Serial`). Each entry:
        1. `srcRegistry := seedBundle(tmpDir, map[string]string{"library/busybox": "1.36"}, platform)`, where
           `platform` is `&v1.Platform{OS: opsys, Architecture: arch}`.
        2. `c := startKindNode(tmpDir, opsys, arch)`.
        3. Run `/tmp/mindthegap import image-bundle --image-bundle /tmp/image-bundle.tar`, adding `--unpack` when
           `unpack` is true. Assert exit code 0.
        4. Let `image := srcRegistry + "/library/busybox:1.36"`. This is the name mindthegap gives the image in
           containerd (`<registry>/<image>:<tag>`), and `srcRegistry` is `127.0.0.1:<port>`. Run
           `ctr -n k8s.io images check -q name==<image>` and assert exit code 0. When `unpack` is true, assert the
           trimmed stdout equals `image`. When it is false, assert the trimmed stdout is empty.
        5. Run `ctr -n k8s.io images check name==<image>` and assert exit code 0. Find the stdout line that starts
           with `image`, then take its last whitespace-separated field. That is the `UNPACKED` column: the `STATUS`
           and `SIZE` columns contain spaces, but the last field is still `UNPACKED`. Assert that field is `true` when
           `unpack` is true and `false` when it is false.
        6. When `unpack` is false, also run `crictl inspecti -q <image>` and assert exit code 0, so an empty
           `check -q` result is not mistaken for a failed import.

      Entries: `Entry("linux/amd64 with --unpack", "linux", "amd64", true)`,
      `Entry("linux/arm64 with --unpack", "linux", "arm64", true)` and
      `Entry("linux/amd64 without --unpack", "linux", "amd64", false)`. arm64 runs under QEMU, as the existing CAPA
      linux/arm64 entry does, and CI sets QEMU up in `checks.yml`. Covers AC-1, AC-4, AC-5 and AC-6.
    - Add `DescribeTable("Variant image", func(unpack bool), ...)`. Each entry:
        1. `srcRegistry := seedBundle(tmpDir, map[string]string{"library/busybox": "1.36"}, platform)`, where
           `platform` is `&v1.Platform{OS: "linux", Architecture: "amd64", Variant: "v9"}`.
        2. `c := startKindNode(tmpDir, "linux", "amd64")`.
        3. Run the import, adding `--unpack` when `unpack` is true, and capture its exit code and combined output.
        4. Without `--unpack`: assert exit code 0, then run `ctr -n k8s.io images ls -q name==<image>` and assert the
           trimmed stdout equals `image`.
        5. With `--unpack`: if the exit code is 0, run the same `images ls` check and assert the image is listed.
           Otherwise assert the output contains `failed to import image(s) from image archive`. Log which branch ran
           (`GinkgoWriter`), so the containerd behaviour is visible in CI output.
        6. Make no `images check` assertion (R4 makes no promise here).

      `v9` is used because no amd64 host reports it, so `ctr`'s default platform never matches it and the test does
      not depend on the runner's CPU. go-containerregistry still selects the image, because mindthegap asks for
      `linux/amd64` with no variant. Entries: `Entry("with --unpack", true)` and `Entry("without --unpack", false)`.
      Covers AC-11 and AC-7.
    - Add `It("Same digest with and without --unpack")`:
        1. Seed one bundle with `seedBundle(tmpDir, map[string]string{"library/busybox": "1.36"}, platform)`, where
           `platform` is `&v1.Platform{OS: "linux", Architecture: "amd64"}`.
        2. Start two containers with `startKindNode(tmpDir, "linux", "amd64")`. Each has its own volume, so their
           state is isolated.
        3. Import into the first without `--unpack` and into the second with `--unpack`, and assert exit code 0 for
           both.
        4. In each container, run `ctr -n k8s.io images ls name==<image>`, find the row that starts with `image`, and
           take its third whitespace-separated field (the `DIGEST` column; the columns are
           `REF TYPE DIGEST SIZE PLATFORMS LABELS`).
        5. In each container, run `crictl inspecti -q -o go-template --template "{{.status.id}}" <image>`, as the
           existing `Success` table does.
        6. Assert the two digests are equal and non-empty, and the two image IDs are equal and non-empty.

      Covers AC-14 and AC-7.
    - New imports this file will need: `v1 "github.com/google/go-containerregistry/pkg/v1"` and
      `mtgconfig "github.com/mesosphere/mindthegap/config"`, both already used in `push_bundle_test.go`.
3. `test/e2e/imagebundle/import_bundle_test.go`, new binary-level group `Context("CLI with fake ctr")` in the same
   `Describe`, holding a `DescribeTable` and three `It` specs:
    - `Skip` unless `runtime.GOOS == "linux"`, because the e2e suite runs only on Linux CI and the seeded images must
      match the host platform. No Docker is needed.
    - Write a fake `ctr` script into `GinkgoT().TempDir()`. It appends `"$*"` as one line to the file named by
      `$CTR_LOG`, prints `boom`, and exits `$CTR_EXIT`.
    - Put the harness in a closure, `runWithFakeCtr(bundle string, args []string, ctrExit int)`, which returns
      `(exitCode int, output string, calls []string)`.
        - It finds the built binary with `artifacts.SelectBinary("mindthegap", runtime.GOOS, runtime.GOARCH)` and runs
          it with `os/exec` as `<bin> import image-bundle --image-bundle <bundle> <args...>`.
        - It sets `cmd.Env` to `os.Environ()` plus `PATH=<fakeDir>:<PATH>`, `CTR_LOG=<file>` and
          `CTR_EXIT=<ctrExit>`, so the test process's own environment does not change.
        - It captures combined output with `CombinedOutput()` and strips ANSI escape sequences with the regular
          expression `\x1b\[[0-9;]*[A-Za-z]`.
        - It returns the exit code (from `*exec.ExitError`'s `ExitCode()`, or 0 when there is no error), the stripped
          output, and the lines of `$CTR_LOG` (none if the file does not exist).
    - The table is `DescribeTable("fake ctr", ...)`. Its function takes `args []string`,
      `ctrExit, wantExit, wantCalls int`, `wantArgsPrefix string` and `wantLines [][]string`. Each entry seeds a
      two-image bundle with `seedBundle(tmpDir, images, platform)`, where `images` is
      `map[string]string{"library/busybox": "1.36", "library/alpine": "3.20"}` and `platform` is
      `&v1.Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH}`. It calls `runWithFakeCtr` and asserts:
        - the exit code equals `wantExit`;
        - `calls` has exactly `wantCalls` lines, each starting with `wantArgsPrefix`, followed by a path ending in
          `docker-archive.tar`;
        - for each `[]string` group in `wantLines`, some single line of the output contains every string in the
          group.
    - Table entries, where `hostPlatform` stands for `runtime.GOOS + "/" + runtime.GOARCH` (fixed for the test
      binary, so it can be built in the `Entry` arguments):
        - "--unpack=false keeps today's command line": args `--unpack=false`, `ctr` exit 0, want exit 0, 2 calls,
          prefix `-n k8s.io images import --no-unpack --all-platforms --digests` followed by a space, no line checks
          (AC-10).
        - "--unpack passes the image platform": args `--unpack`, `ctr` exit 0, want exit 0, 2 calls, prefix
          `-n k8s.io images import --platform=<hostPlatform> --digests` followed by a space, no line checks (AC-10).
        - "--unpack fails fast": args `--unpack`, `ctr` exit 1, want exit 1, 1 call, the same prefix as the previous
          entry, and line groups `{"WRN", "boom"}`, `{"✗", "Importing 127.0.0.1:"}` and
          `{"failed to import image(s) from image archive"}` (AC-9).
    - `WRN` and `✗` are the markers `dkp-cli-runtime/core` v0.7.4 uses for `Warn` and for
      `EndOperationWithStatus(output.Failure())`, as the reviewer reported. The library source was not available to
      check them. If the implementer finds different markers in v0.7.4, use the library's actual markers and note it
      in the PR. `boom` can only come from `out.Warn(string(ctrOutput))`, because `ctr` runs with `CombinedOutput()`
      and its output never streams to the terminal.
    - `It("--unpack forwards the config variant")`: seed a one-image bundle with `seedBundle` and platform
      `&v1.Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH, Variant: "v9"}`. Call
      `runWithFakeCtr(bundle, []string{"--unpack"}, 0)`. Assert exit code 0 and exactly one call starting with
      `-n k8s.io images import --platform=<hostPlatform>/v9 --digests` followed by a space (AC-13).
    - Two specs for AC-12 use a bundle built from an image whose config has no architecture. Build it inline in the
      test with go-containerregistry, without changing `SeedMultiArchImage`:
        1. Make a `random.Image(64, 1)` and set its config `OS` to `runtime.GOOS` and `Architecture` to `""` with
           `mutate.ConfigFile`.
        2. Append it to `empty.Index` with `mutate.AppendManifests` and descriptor platform
           `{OS: runtime.GOOS, Architecture: runtime.GOARCH}`.
        3. `remote.WriteIndex` it to a `helpers.StartLocalRegistry` registry as `library/noarch:1.0`.
        4. Write the images file and build the bundle with `helpers.CreateBundleImages(..., hostPlatform)`.

      The specs:

        - `It("--unpack rejects a config without architecture")`: `runWithFakeCtr(bundle, []string{"--unpack"}, 0)`.
          Assert exit code 1, that the output contains `failed to determine platform of image` and
          `image config does not declare os and architecture`, and zero `ctr` calls.
        - `It("default path still imports a config without architecture")`: `runWithFakeCtr(bundle, nil, 0)`. Assert
          exit code 0 and exactly one `ctr` call starting with
          `-n k8s.io images import --no-unpack --all-platforms --digests`, followed by a space.
    - Covers AC-9, AC-10, AC-12 and AC-13. Without the product change, the `--unpack` cases exit 1 with
      `unknown flag: --unpack`. If the loop stopped failing fast, "--unpack fails fast" would fail on the call count.
      If mindthegap filled in `runtime.GOARCH`, the AC-12 `--unpack` spec would fail on the call count. If the variant
      were dropped, AC-13 would fail on the prefix.
    - New imports for these specs: `github.com/google/go-containerregistry/pkg/v1/{empty,mutate,random,remote}` and
      `github.com/google/go-containerregistry/pkg/name`. All are already used in `test/e2e/helpers/helpers.go`.

Acceptance criteria satisfied: AC-1 through AC-14.

Version differences: none. The change is for `main` only, with no backport (Decisions).

## Merge order

1. mesosphere/mindthegap: the only repository. Product code, unit test, e2e and README go in one pull request with a
   `feat:` title (release-please).

## Test strategy

- Unit: `containerd/ctr_test.go` checks the exact `ctr` argv for no unpack, unpack, unpack with variant, and the error
  path, with no containerd needed. CI runs it on Linux in `devbox run -- task test:unit` (`checks.yml`). macOS CI does
  not run unit tests.
- End to end: `devbox run -- task test:e2e` (CI job `e2e-test`, ubuntu-24.04 with Docker and QEMU arm64) builds the
  release binaries and runs `test/e2e/imagebundle`. The kind-node specs fail rather than skip in CI when Docker is
  unavailable.
    - `Success with --unpack` proves on a real containerd 2.x (guarded by AC-6), using both `check -q` and the
      `UNPACKED` column, that `--unpack` unpacks host-platform images on amd64 and arm64, and that the default still
      does not unpack in fresh state.
    - `Same digest with and without --unpack` proves the flag does not change the recorded digest or image ID.
    - `Variant image` proves that `--unpack` never exits 0 without importing an unsupported variant image, and that
      the default path still imports it.
    - The existing table proves that moving to kind-node v1.37.4 and a privileged container did not break the default
      import path.
    - `CLI with fake ctr` proves, on the built binary:
        - the exact command lines for `--unpack=false` and `--unpack`;
        - that the config variant is forwarded;
        - fail-fast with exit status 1 and the `WRN` and `✗` diagnostics;
        - the named error for a config without architecture, with `ctr` never run;
        - that the default path is unaffected by the platform checks.
- Local focus: `E2E_LABEL=import devbox run -- task test:e2e` runs only the import specs.
- Manual check for the reviewer, optional: reproduce the ticket on any containerd 2.x host with
  `mindthegap import image-bundle --image-bundle bundle.tar --unpack`, then
  `ctr -n k8s.io images check -q name==docker.io/library/busybox:1.36` lists the image.

## Unknowns

Defaults taken in this spec, for a person to confirm:

- Scope of `--unpack`: the promise is narrowed rather than adding machinery. `--unpack` is supported only for images
  whose config declares `os` and `architecture` and whose platform matches containerd's default platform. R8 is
  claimed only for those images, and verified only on kind-node v1.37.4's containerd.
    - For other images, `--unpack` promises only that mindthegap never exits 0 without importing the image, and the
      README says so (R10). Per the review, stock containerd 2.0's transfer unpacker builds its matcher from the host
      default platform, so such images fail there. That was not checked here.
    - A person may instead want mindthegap to reject unsupported images up front by comparing them with the host
      platform. That was not chosen, because mindthegap cannot know containerd's default matcher.
- Platform argument: `--platform=<the selected image's own config platform>` replaces `--all-platforms` on the
  unpack path (R2). Two assumptions were not checked against containerd source (no network):
    - for supported images, `ctr images import --platform=<p>` imports and unpacks a single-image docker archive
      whose config platform equals `<p>`, on 2.x;
    - containerd 2.0.0/2.0.1 unpack works when `--platform` is set; the reported bug concerns `--all-platforms`.

  `Success with --unpack` checks the first on the kind-node containerd only.
- Missing `os` or `architecture`: with `--unpack`, such images fail with a named error before `ctr` runs (R11), and
  mindthegap fills in nothing. Without `--unpack` they import as today. Supporting them would need rewriting the
  config before export, which changes the image digest, so it was not chosen.
- Variant test fixture: `linux/amd64/v9` was chosen so the mismatch with `ctr`'s default platform is deterministic.
  If containerd rejects `v9` when parsing `--platform`, the `Variant image` `--unpack` entry still passes on the
  "fails loudly" branch, which is the narrowed promise. The fake-`ctr` spec (AC-13) does not depend on containerd.
- Output markers: `WRN` and `✗` come from the review's reading of `dkp-cli-runtime/core` v0.7.4. They were not
  checked here. The implementer uses the library's actual markers if they differ.
- Digest columns: AC-14 assumes `ctr images ls` prints `REF TYPE DIGEST SIZE PLATFORMS LABELS`, with the target
  digest third. If the kind-node `ctr` differs, take the `DIGEST` column by header position instead.
- Docker in CI: Docker being unavailable fails the kind-node specs when `CI` is set and skips them otherwise. If a
  person wants local runs to fail too, remove the skip branch.
- Kind-node image scope: the ticket says to use `ghcr.io/nutanix-cloud-native/kind-node:v1.37.4` "across all test
  suites". Only `import_bundle_test.go` starts a containerd container, so that file is moved to v1.37.4 completely,
  including the existing table. No other suite changes.
- Seeded image: the e2e uses random images seeded with `helpers.SeedMultiArchImage`, not Docker Hub `busybox:1.36`
  as in the ticket. This follows #1124 and avoids rebuild and rate-limit flakiness.
- Flag name and help text: `--unpack` as the ticket proposes, with the R9 help text.
- Unpack failure: fail the command, as for any `ctr` error today (R6), rather than warn and continue.

Not established, because there was no network access to ghcr.io:

- The containerd version in kind-node:v1.37.4. It is assumed to be 2.x, and the AC-6 guard fails the e2e run if it
  is not.
- Whether kind-node:v1.37.4 publishes both linux/amd64 and linux/arm64. The implementer checks this as the Plan's
  precondition. If arm64 is missing, the work stops and a person decides between three options: wait for or publish
  an arm64 tag, drop arm64 coverage on purpose, or keep arm64 on another image.
- Whether unpack in the test container needs `Privileged: true` and a volume at `/var/lib/containerd`. This is how kind
  runs the image, and the overlayfs snapshotter needs mounts and a non-overlay upper directory, but the existing
  unprivileged setup has never exercised unpack.

## Responses to review

PR #1127 feedback:

- P-1 (fix markdown failures): fixed. The spec now has the repo's Markdown license header, lines of at most 120
  characters (MD013), nested lists indented 4 spaces (MD007), and no code span with a leading space (MD038). It was
  checked against `.markdownlintrc` by hand and with a script, because markdownlint is not installed here and could
  not be fetched.
- P-2 (no backport): fixed. Moved to Decisions and Exclusions. The backport Unknown and the version-difference notes
  are removed.
- P-3 (only 2.x is fine): fixed. Added R12 (containerd 2.x only, 1.x unsupported with `--unpack`) and updated
  Decisions, R10/README, Exclusions and Compatibility. The minimum-version Unknown and the 1.x expectations are
  removed.
- P-4 (signature OK to break): fixed. Moved to Decisions and Compatibility, and the Unknown is removed.
- P-5 (ownership updated): fixed. The Unknown is removed and recorded in Decisions.

Spec review, round 4:

- F-1: fixed. R10 and the README change now say that `--unpack` is supported on containerd 2.x only and only for
  images whose config declares an OS and architecture matching containerd's default platform. They also say that any
  other image can stop the import part way through, with earlier images already imported, and that leaving the flag
  out keeps the previous behaviour.
- F-2: fixed. Added AC-13 and the fake-`ctr` spec "--unpack forwards the config variant", which asserts
  `--platform=<GOOS>/<GOARCH>/v9`.
- F-3: fixed. Added AC-14 and the e2e spec `Same digest with and without --unpack`, which imports one bundle into two
  isolated kind-node containers and compares the target digest and the image ID.
- F-4: fixed. The unit test plan and Test strategy now say only Linux CI runs unit tests, and that `checks-macos.yml`
  only builds and smoke-tests.
