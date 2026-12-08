# (Unofficial) Terraform Provider for CircleCI

[![CircleCI](https://dl.circleci.com/status-badge/img/gh/kelvintaywl/terraform-provider-circleci/tree/main.svg?style=shield)](https://dl.circleci.com/status-badge/redirect/gh/kelvintaywl/terraform-provider-circleci/tree/main)

## Usage

To use this provider, refer to https://registry.terraform.io/providers/kelvintaywl/circleci/latest

The rest of the README is mainly focused on how to develop on this source code.

## Support status

| Provider Block | Status | Remarks |
| --- | --- | --- |
| api_token | Done :white_check_mark: | $CIRCLE_TOKEN supported |
| hostname | Done :white_check_mark: | $CIRCLE_HOSTNAME supported |

| Data Source | Status | Remarks |
| --- | --- | --- |
| Webhooks | Done :white_check_mark: | |
| Project | Done :white_check_mark: | |
| Checkout keys | Done :white_check_mark: | |
| Context | Done :white_check_mark: | |
| Runner Resource-Classes | Done :white_check_mark: | |
| Runner Tokens | Done :white_check_mark: | |

| Resource | Status | Import supported? |
| --- | --- | --- |
| Webhook | Done :white_check_mark: | :white_check_mark: |
| Schedule | Done :white_check_mark: | :white_check_mark: |
| Project | Done :white_check_mark: | |
| Project Environment Variable | Done :white_check_mark: | |
| Checkout key | Done :white_check_mark: | |
| Context | Done :white_check_mark: | :white_check_mark: |
| Context Environment variable | Done :white_check_mark: | |
| Runner Resource-class | Done :white_check_mark: | :white_check_mark: |
| Runner Token | Done :white_check_mark: | |

## Examples

See [sandbox](sandbox/main.tf)

## Development

```console
# this project uses go 1.19
$ go mod download

# or, if you want to upgrade the Go dependencies too
$ go get -u
$ go mod tidy

# to build the go binary, and "install" to your local provider directory
# NOTE: this is a one-time action
$ make init

# whenever we make changes to the code
$ make build
# this then tries to terraform apply the sandbox
$ make tf.plan

# when you are ready to apply
$ make tf.apply

# destroy, as needed
$ make tf.destroy
```

## Testing

We run acceptance tests against an actual CircleCI organizations and projects:

| Type | Org | Project |
| --- | --- | --- |
| GitHub OAuth | https://github.com/kelvintaywl-tf | https://github.com/kelvintaywl-tf/tf-provider-acceptance-test-dummy |
| Gitlab (standalone) | https://gitlab.com/ktwl411/ | https://gitlab.com/ktwl411/loren-ipsum |

```console
# Run acceptance tests
$ export CIRCLE_TOKEN="user API token that can manage the organization and project"
$ make testacc
```

This is so as to contain the "blast radius" of the acceptance tests.
In worst case, this organization and project is affected, but not more.

In addition, the CircleCI API token used belongs to a [user](https://github.com/orgs/kelvintaywl-tf/people/ktwl41) that is not tied to [my main CircleCI user account](http://github.com/kelvintaywl).

## Docs

```console
# to generate docs
# check docs/index.md
$ make docs
```

See [docs](docs/index.md)

## Releasing

This fork releases to PlayOn's Artifactory, not to the Terraform Registry or GitHub.
A tag `vX.Y.Z` on `main` starts the `release` workflow in [.circleci/config.yml](.circleci/config.yml). It builds with [GoReleaser](https://goreleaser.com/) ([.goreleaser.yml](.goreleaser.yml)), signs `SHA256SUMS` with our GPG key, and uploads the zips, `SHA256SUMS` and `.sig` to
`cloudeng-terraform-providers/playon/circleci/<version>/` on `playon.jfrog.io` ([scripts/publish-to-artifactory.sh](scripts/publish-to-artifactory.sh)).
A published version is never overwritten: the token has no delete permission, so re-releasing a version needs a new tag.

```console
# NOTE: make sure documents are generated!
$ git tag vX.Y.Z -m "some message"
$ git push origin vX.Y.Z
```

Consume it as `source = "playon.jfrog.io/cloudeng-terraform-providers-rt-ns-playon/circleci"`.

One-time setup, outside this repo:

- The `cloudeng-terraform-providers` repository, its permission and the `cloudeng-terraform-providers-publish` token come from `playon/iac-artifactory`.
- Create the CircleCI context `terraform-provider-circleci-release` with `GPG_PRIVATE_KEY` (base64 of the armored private key), `GPG_PASSPHRASE`, `GPG_FINGERPRINT` and `ARTIFACTORY_ACCESS_TOKEN`. Restrict it to this project and to tags matching `v<x>.<y>.<z>`.
- Upload the matching public key to JFrog and select it as the repository's primary key pair.

To rehearse a build and signing locally with a throwaway key, tag locally, then run
`GPG_FINGERPRINT=<fpr> GPG_PASSPHRASE_FILE=<file> goreleaser release --clean --skip=publish,validate`.

## Notes

This depends on a CircleCI Go SDK I (auto) generated:
https://github.com/kelvintaywl/circleci-go-sdk


## Why this is taking longer than I expected

1. I am unfortunately not a Go programmer. See [Hashicorp's stance on support for other languages here](https://developer.hashicorp.com/terraform/plugin/sdkv2/best-practices/other-languages)
2. There is [a template you are encouraged to use](https://github.com/hashicorp/terraform-provider-scaffolding-framework) but the internal implementation is missing, so not knowing how to use [the framework](https://github.com/hashicorp/terraform-plugin-framework) and Go makes it tougher.
3. The provided [framework (SDK)](https://github.com/hashicorp/terraform-plugin-framework) is new, so older providers are not using it, which also makes it difficult to refer to example codes.
