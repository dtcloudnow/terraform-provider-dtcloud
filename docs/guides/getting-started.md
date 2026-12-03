---
# Guides are hand-written. tfplugindocs copies this file to docs/guides/ on
# `make docs`; editing docs/guides/ directly is lost on the next run.
page_title: "Getting started with the dtcloud provider"
subcategory: "Guides"
---

# Getting started

This walks through building your first machine on DT Cloud with Terraform: what you need before
you start, what a minimal configuration looks like, and what to expect from each command. It
assumes no prior Terraform.

## What Terraform does here

You write a file describing what you want. Terraform works out the difference between that and
what exists, then makes the calls to close the gap.

That is the whole idea, and it is what makes it different from a script that calls the API. A
script says *do these steps*. Terraform says *this is the result I want* — so running it twice
changes nothing the second time, and running it after someone edited things by hand puts them
back.

## 1. Install Terraform

Download it from [releases.hashicorp.com](https://releases.hashicorp.com/terraform/) and put the
binary on your `PATH`.

```sh
terraform version
```

## 2. Get your credentials

You need three things from the DT Cloud console: an **API access key**, an **API secret key**,
and the **region (server) id** your project lives in.

Pick whichever way suits you — the provider takes them from the first place that has them.

### Configure the machine once (recommended)

The provider carries a `configure` command. It asks for the three values, checks them against the
API before saving anything, and writes them to your user configuration directory with owner-only
permissions. Every configuration on the machine then works with an empty provider block and no
credentials in sight -- unless your key reaches more than one project; see below.

The command is the provider binary itself, which Terraform downloads into the configuration's
folder rather than onto your `PATH`, so typing `terraform-provider-dtcloud configure` alone ends in
"command not found". Run `terraform init` in a folder whose `.tf` file declares the provider -- the
`terraform` block from step 4 is enough -- then call the binary from there:

```sh
terraform init
.terraform/providers/registry.terraform.io/dtcloudnow/dtcloud/<version>/<os>_<arch>/terraform-provider-dtcloud_v<version> configure
```

For example, version 26.0.1 on Linux:

```sh
.terraform/providers/registry.terraform.io/dtcloudnow/dtcloud/26.0.1/linux_amd64/terraform-provider-dtcloud_v26.0.1 configure
```

On Windows, in PowerShell:

```powershell
& (Get-ChildItem .terraform\providers\registry.terraform.io\dtcloudnow\dtcloud\*\*\terraform-provider-dtcloud_v*.exe).FullName configure
```

It is run once per machine, not once per configuration. Pass `-api-url` when your account is not
on the default endpoint. A `terraform plan` without credentials also prints the full path to the
command in its error.

### Or let Terraform ask, per configuration

Declare the values as variables with no default and Terraform prompts for them on the first
`plan`:

```hcl
variable "dtcloud_access_key" {
  type      = string
  sensitive = true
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

`dtcloud_api_url` has a default, so Terraform does not ask for it: production,
`https://console.dt.net.tr/api/v1`, which is also what the provider uses when `api_endpoint` is left
out. Change it to work in another environment, such as a test environment. Put
the values in `terraform.tfvars` once you tire of typing them, and add that file to your
`.gitignore`.

### Or environment variables, which is what CI should use

```sh
export DTCLOUD_ACCESS_KEY="..."
export DTCLOUD_SECRET_KEY="..."
export DTCLOUD_REGION_ID="2"
export DTCLOUD_API_URL="https://console.dt.net.tr/api/v1" # production; change it for another environment
```

These override the configuration file, so a build agent never picks up a developer's account.
`DTCLOUD_API_URL` can be left out for production.

### If your key reaches more than one project

An account can have several projects in a region. The provider then needs to be told which one
this configuration manages, and does not start without it: the error lists the projects with
their ids, and `configure` asks and prints the line too. Put it in the provider block:

```hcl
provider "dtcloud" {
  project_id = "fedcba9876543210fedcba9876543210"
}
```

It goes in the configuration, not in the machine's configuration file, so that each folder can
manage its own project. The provider switches the account's selected project to it, and the
console shows that project too afterwards.

~> **Keep credentials out of your `.tf` files.** Anything written there goes into version
control, and `terraform.tfstate` is not encrypted either. Any of the three ways above keeps
both clean.

-> Keep an empty `provider "dtcloud" {}` block in your configuration even when it needs no
arguments. Without one, a credentials problem is reported by Terraform first as *"requires
explicit configuration"*, which points you the wrong way.

## 3. Find the ids you will need

A VM needs a flavor, an image, a network, a security group and a storage policy. Look them up
once and note the ids:

```hcl
data "dtcloud_networks" "virtual" {
  network_type = "Virtual"
}

output "networks" {
  value = [for n in data.dtcloud_networks.virtual.networks : "${n.name} ${n.id} ${n.cidr}"]
}
```

```sh
terraform apply    # data sources only — nothing is created
terraform output networks
```

## 4. Write the configuration

Create `main.tf`:

```hcl
terraform {
  required_providers {
    dtcloud = {
      source  = "dtcloudnow/dtcloud"
      version = "~> 26.0.0"
    }
  }
}

provider "dtcloud" {
  # project_id = "..."   # only when your key reaches more than one project
}

resource "dtcloud_ssh_key" "mine" {
  name       = "my-key"
  public_key = file("~/.ssh/id_rsa.pub")
}

resource "dtcloud_vm" "first" {
  name      = "my-first-vm"
  flavor_id = "<flavor id>"
  key_name  = dtcloud_ssh_key.mine.name

  network {
    uuid            = "<network id>"
    security_groups = ["<security group id>"]

    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = 0
    volume_size           = 20
    source_type           = "image"
    device_type           = "disk"
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "<storage policy>"
    uuid                  = "<image id>"
  }
}

output "address" {
  value = dtcloud_vm.first.primary_ip
}
```

Two things that trip people up on the first try:

* **At least one of `key_name`, `user_data` or `script` is required.** They are the only ways
  in; a VM with none of the three boots with no way to log into it.
* **Leave `fixed_ip` out unless you want a specific address.** The provider then asks for one
  address and the platform allocates it; `primary_ip` reports it after apply. Without
  `security_groups` the interface gets the project's default group.

## 5. Run it

```sh
terraform init      # download the provider — once per directory
terraform plan      # show what would change; creates nothing
terraform apply     # do it, after you confirm
```

Read the plan before confirming. The symbols are the whole story:

| Symbol | Meaning |
|--------|---------|
| `+` | will be created |
| `~` | will be changed in place |
| `-` | **will be destroyed** |
| `-/+` | will be **destroyed and recreated** |

`-/+` is the one to slow down for. It means an argument changed that the platform cannot change
on a live instance, so the only way to reach the state you asked for is to rebuild. Every
resource page lists which arguments do that.

## 6. Change something

Edit `name` in the file and run `terraform plan` again. You will see `~` — a rename happens in
place. Now try changing the network id: that shows `-/+`, because it cannot.

## 7. Tear it down

```sh
terraform destroy
```

This deletes everything in the configuration. There is no undo.

## Adopting machines that already exist

If a VM was built in the console and you want Terraform to manage it, `terraform import` writes
it into state without touching the machine:

```sh
terraform import dtcloud_vm.first <vm-id>
terraform plan
```

The plan afterwards is the important part. Terraform fills in what the API reports. Anything it
cannot read stays empty in state, and when such an argument forces a new resource, the first plan
proposes to rebuild the machine. Each resource page lists those arguments and how to keep the
imported resource.

## Storing files: your first bucket (optional)

Buckets live on the S3 object storage service, which has its own address and keys. Skip this
section if you do not use it: nothing above needs it.

1. In the console, open **My Products**, select your S3 product, and go to its
   **Authentication Info** tab. Choose **Generate Access Key** and note the access key and the secret
   key -- it is shown only once. The endpoint is under **API Information** on the same tab.
2. Give Terraform the keys through the environment, and the endpoint in the provider block:

   ```sh
   export DTCLOUD_S3_ACCESS_KEY="..."
   export DTCLOUD_S3_SECRET_KEY="..."
   ```

   ```hcl
   provider "dtcloud" {
     s3 {
       endpoint = "https://<endpoint address>"
     }
   }
   ```

3. Describe a bucket and apply. Bucket names are shared by every account on the service, so give
   yours a name of your own, such as your organisation's:

   ```hcl
   resource "dtcloud_s3_bucket" "logs" {
     name = "acme-logs"

     versioning {
       enabled = true
     }

     lifecycle_rule {
       id              = "expire-old-logs"
       expiration_days = 30
     }
   }
   ```

   ```sh
   terraform apply
   ```

The key you generated is Terraform's own. A product allows two keys, so one is left for an
application, which `dtcloud_s3_access_key` creates and revokes with the rest of the configuration:

```hcl
resource "dtcloud_s3_access_key" "app" {
  service_id = 5450 # the S3 product's Product ID under My Products
}
```

Its `access_key`, `secret_key` and `endpoint` are what the application needs. The secret is kept in
the state file, so keep that file private.

## Where to go next

* Every resource and data source has its own page with arguments, attributes, timeouts and
  import format.
* `examples/` in the provider repository holds working configurations for each service —
  these are the same files used to test the provider against the live platform.
