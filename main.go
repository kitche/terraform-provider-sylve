package main

import (
	"context"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
)

const address = "registry.opentofu.org/local/sylve"

func main() {
	if err := providerserver.Serve(context.Background(), func() provider.Provider { return &sylveProvider{} }, providerserver.ServeOpts{Address: address}); err != nil {
		log.Fatal(err)
	}
}
