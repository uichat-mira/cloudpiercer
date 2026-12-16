package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if len(os.Args) < 2 {
		if nativeDeviceCandidate() {
			if err := nativeWelcome(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Fatal(err)
			}
			return
		}
		log.Fatal("usage: cloudpiercer server|device|device-setup|device-check|device-service|update|version|smoke|pair|pair-request|pair-approve|prepare-dc [flags]")
	}
	if os.Args[1] == "update" {
		if err := releaseUpdate(ctx, os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if nativeDeviceCandidate() && isNativeCLICommand(os.Args[1]) {
		if err := nativeCLI(ctx, os.Args[1], os.Args[2:]); err != nil && !errors.Is(err, context.Canceled) {
			log.Fatal(err)
		}
		return
	}
	var err error
	switch os.Args[1] {
	case "version":
		err = version(os.Args[2:])
	case "device-service":
		err = deviceService(ctx, os.Args[2:])
	case "device-setup":
		err = deviceSetup(ctx, os.Args[2:])
	case "device-check":
		err = deviceCheck(ctx, os.Args[2:])
	case "prepare-dc":
		err = prepareDC(os.Args[2:])
	case "server":
		err = server(ctx, os.Args[2:])
	case "device":
		err = device(ctx, os.Args[2:])
	case "smoke":
		err = smoke(ctx, os.Args[2:])
	case "pair":
		err = pairClient(ctx, os.Args[2:])
	case "pair-request":
		err = pairRequest(os.Args[2:])
	case "pair-approve":
		err = pairApprove(os.Args[2:])
	default:
		err = errors.New("unknown subcommand")
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

// prepareDC is an explicit local provisioning step, never part of startup.
func prepareDC(args []string) error {
	f := flag.NewFlagSet("prepare-dc", flag.ContinueOnError)
	entry := f.String("entry", "", "absolute dist/index.js of a dedicated installed DC package")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected prepare-dc arguments")
	}
	if err := dc.PrepareEntry(*entry); err != nil {
		return err
	}
	log.Print("DC provider prepared; eager Chrome download removed")
	return nil
}
