# Terraform Provider for DT Cloud

Manage DT Cloud (CMP) infrastructure with Terraform: virtual machines, networks, routers,
security groups, elastic IPs, volumes, snapshots, images, load balancers and Kubernetes clusters,
together with read-only data sources for the catalogue and your account.

The full reference for every resource and data source is on the
[Terraform Registry](https://registry.terraform.io/providers/dtcloudnow/dtcloud/latest/docs).

## Requirements

- Terraform 1.0 or later
- A DT Cloud account with an API access key and secret key

## Getting started

Declare the provider:

```hcl
terraform {
  required_providers {
    dtcloud = {
      source  = "dtcloudnow/dtcloud"
      version = "~> 26.0.0"
    }
  }
}

provider "dtcloud" {}
```

`terraform init` downloads it into the folder's `.terraform` directory, not onto your `PATH`. The
provider is also its own setup command, so save your credentials once by calling it from there:

```sh
terraform init
.terraform/providers/registry.terraform.io/dtcloudnow/dtcloud/<version>/<os>_<arch>/terraform-provider-dtcloud_v<version> configure
```

It asks for your access key, secret key and region, checks them against the API before saving
anything, and writes them to your user configuration directory with owner-only permissions.
Every configuration on the machine then works with the empty `provider` block above -- plus a
`project_id` when the key reaches more than one project in the region, which `configure` asks for
and prints. A `terraform plan` without credentials also prints the full path to the command in
its error.

Then describe what you want and apply it:

```hcl
resource "dtcloud_ssh_key" "me" {
  name       = "my-key"
  public_key = file("~/.ssh/id_rsa.pub")
}
```

```sh
terraform apply
```

## Credentials

| Argument       | Environment variable | Notes                                           |
|----------------|----------------------|-------------------------------------------------|
| `access_key`   | `DTCLOUD_ACCESS_KEY` |                                                 |
| `secret_key`   | `DTCLOUD_SECRET_KEY` | Sensitive.                                      |
| `api_endpoint` | `DTCLOUD_API_URL`    | Base URL of the API; defaults to production.    |
| `region_id`    | `DTCLOUD_REGION_ID`  | The region every call is made in.               |
| `project_id`   | `DTCLOUD_PROJECT_ID` | The project to work in; not from the file.      |

`access_key`, `secret_key` and `region_id` are always required. `api_endpoint` defaults to
production, `https://console.dt.net.tr/api/v1`; set it to work in another environment. There are
three ways to supply them; values resolve highest first from the `provider` block, the environment,
and the configuration file. Whichever you use, keep credentials out of your `.tf` files, which end
up in version control.

`project_id` is required as soon as the key reaches more than one project in the region; with a
single project it can be left out. Without it the provider refuses to start, and its error lists the
projects with their ids. It belongs to the configuration, not to the machine: set it in the
`provider` block (or `DTCLOUD_PROJECT_ID` in CI); the configuration file does not hold it, so two
configurations on one machine can work in two projects. The provider switches the user's selection to
that project when it starts, and stops if it moves while Terraform runs. The provider documentation's "Projects" section explains
the details, including why Terraform is best given a key of its own.

### Save them once with `configure`

The way shown in [Getting started](#getting-started): the values go to a file in your user
configuration directory, and every configuration on the machine works with an empty `provider`
block, apart from the `project_id` described above.
`--profile <name>` saves a second account, selected with the `profile` argument or
`DTCLOUD_PROFILE`.

### Let Terraform ask, per project

Declare the values as variables and pass them to the provider. Terraform asks for every variable
that has no default and no value yet:

```hcl
variable "dtcloud_access_key" {
  type = string
}

variable "dtcloud_secret_key" {
  type      = string
  sensitive = true
}

variable "dtcloud_region_id" {
  type = string
}

variable "dtcloud_api_url" {
  type    = string
  default = "https://console.dt.net.tr/api/v1" # production; change it for another environment
}

provider "dtcloud" {
  access_key   = var.dtcloud_access_key
  secret_key   = var.dtcloud_secret_key
  region_id    = var.dtcloud_region_id
  api_endpoint = var.dtcloud_api_url
}
```

`dtcloud_api_url` has a default, production, so Terraform does not ask for it; change it to work in
another environment. To stop being asked on every run, put the values in a `terraform.tfvars` next
to your configuration and add that file to `.gitignore`:

```hcl
dtcloud_access_key = "..."
dtcloud_secret_key = "..."
dtcloud_region_id  = "2"
```

### Environment variables

The right choice for CI. They override the configuration file, so a build agent never inherits a
developer's account:

```sh
export DTCLOUD_ACCESS_KEY="..."
export DTCLOUD_SECRET_KEY="..."
export DTCLOUD_REGION_ID="2"
export DTCLOUD_API_URL="https://console.dt.net.tr/api/v1" # production; change it for another environment
```

`DTCLOUD_API_URL` can be left out for production.

## Examples

[`examples/scenarios/`](examples/scenarios) holds complete configurations for each service, from a
single SSH key to a load balancer in front of your virtual machines.

## Development

`make test` runs the unit tests and the tests against a fake API. They need no account.

`make testacc` runs the acceptance tests against the real API. They create real resources, which
count against quota and can cost money, so run them only in a project set aside for testing:
they need `DTCLOUD_ACCESS_KEY`, `DTCLOUD_SECRET_KEY`, `DTCLOUD_API_URL`, `DTCLOUD_REGION_ID` and
`DTCLOUD_TEST_PROJECT_ID`, and refuse to work in any other project. Narrow a run with `PKG` and
`TESTS`, e.g. `make testacc PKG=sshkey`. Everything they create is named `tf-acc-test-*`, and
`make sweep` deletes what an interrupted run left behind in the test project.

## License

[Apache License 2.0](LICENSE)
