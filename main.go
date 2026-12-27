package main

import (
	"context"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"virtax-declarative/internal/provider"
)

func main() {
	if err := providerserver.Serve(context.Background(), provider.New, providerserver.ServeOpts{
		Address: "registry.terraform.io/virtax-declarative/virtax", ProtocolVersion: 6,
	}); err != nil {
		log.Fatal(err)
	}
}
