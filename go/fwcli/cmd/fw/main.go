// Command fw is the FlowCatalyst framework's tool: fw new, fw skills update, fw version (package
// fwcli). Run it with
//
//	go run github.com/flowcatalyst/framework/go/fwcli/cmd/fw@latest new ...
package main

import (
	"os"

	"github.com/flowcatalyst/framework/go/fwcli"
)

func main() {
	os.Exit(fwcli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
