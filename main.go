// Command terraform-provider-piratetm is the PirateTM Terraform provider.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/piratetm/piratetm-tf-provider/internal/provider"
)

// version is set by the release build (goreleaser: -X main.version=…).
var version = "dev"

//go:generate go tool tfplugindocs generate --provider-name piratetm

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers like delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/piratetm/piratetm",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err.Error())
	}
}
