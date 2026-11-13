// Command basic drives one Shelly relay without a config file.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/shelly"
)

const operationTimeout = 10 * time.Second

func main() {
	if len(os.Args) != 2 {
		log.Fatalf("usage: %s <shelly-address>", os.Args[0])
	}

	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()

	controller := shelly.New(os.Args[1], shelly.WithCredentials(credentials.New("", "SHELLY_PASSWORD", os.LookupEnv)))
	endpoint, err := controller.Endpoint("0")
	if err != nil {
		log.Fatal(err)
	}
	if err := endpoint.SetPower(ctx, true); err != nil {
		log.Fatal(err)
	}
	state, err := endpoint.State(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("on=%t\n", state.On)
}
