package main

import (
	"os"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud"
	"github.com/dtcloudnow/terraform-provider-dtcloud/internal/setup"
	"github.com/hashicorp/terraform-plugin-sdk/v2/plugin"
)

func main() {
	// Terraform runs this binary without arguments over gRPC. A known first
	// argument means a person ran it; anything else goes to the plugin.
	if len(os.Args) > 1 && (os.Args[1] == "configure" || os.Args[1] == "-configure") {
		os.Exit(setup.Run(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}

	plugin.Serve(&plugin.ServeOpts{
		ProviderFunc: dtcloud.Provider,
	})
}
