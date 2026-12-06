---
title: How to verify a release download
description: Check that a prebuilt Piko CLI or language-server archive came from the official release and has not been altered.
nav:
  sidebar:
    section: "how-to"
    subsection: "tooling"
    order: 20
---

# How to verify a release download

Verify a downloaded `piko` or `pikopls` archive in two steps. First, use the signature to confirm that the release workflow signed the checksums file. Then check your archive against that file. Download the files from the [Piko releases page](https://github.com/piko-sh/piko/releases).

## Download the files

From the same release, download the archive for your platform together with these three files:

- `checksums-sha256.txt`
- `checksums-sha256.txt.sig`
- `checksums-sha256.txt.cert`

## Verify the checksums file

Install [cosign](https://docs.sigstore.dev/cosign/system_config/installation/), then run the following command in the download folder. Replace `v1.2.3` with the tag of the release you downloaded:

```bash
cosign verify-blob \
  --signature checksums-sha256.txt.sig \
  --certificate checksums-sha256.txt.cert \
  --certificate-identity "https://github.com/piko-sh/piko/.github/workflows/release.yml@refs/tags/v1.2.3" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  checksums-sha256.txt
```

Continue when `cosign` exits successfully. If verification fails, check that the tag, certificate, signature and checksums file all belong to the same release.

## Check the archive

Next, confirm that the archive matches the checksum in the verified file:

```bash
sha256sum --ignore-missing --check checksums-sha256.txt
```

On macOS, run `shasum -a 256 --ignore-missing --check checksums-sha256.txt` instead. Either command prints `OK` next to the archive name when the archive is intact.

## Verify a single file directly

Each signed archive has its own `.sig` and `.cert` files. To verify an archive directly, run the same `cosign verify-blob` command with the archive and its matching signature and certificate.

## See also

- [Install Piko](../get-started/install.md) for the `go install` route and the project wizard.
- [CLI reference](../reference/cli.md) for every `piko` subcommand.
- [How to set up the Piko LSP in your editor](lsp-setup.md) for installing the language server.
