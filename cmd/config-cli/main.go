package main

// cli:allow-print

// =============================================================================
// ESSENTIAL PROCESS:
// Command-line interface for inspecting initial configuration state and
// subscribing to live dynamic updates from the fleet configuration server.
//
// DATA FLOW:
// 1. Input: CLI flag `--profile` (defaults to "standalone").
// 2. Logic: Instantiates distconf.NewE(profile) fail-fast, prints snapshot, listens for updates.
// 3. Output: Formatted configuration key-values rendered to stdout in real-time.
//
// KEY PARAMETERS:
// - profile: Selected operational profile (standalone, test, staging, production).
// =============================================================================

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	distconf "github.com/Bastien-Antigravity/distributed-config"
)

// -----------------------------------------------------------------------------

func main() {
	profile := flag.String("profile", "standalone", "Configuration profile (standalone, test, staging, production)")
	flag.Parse()

	fmt.Printf("Starting Config CLI with profile: %s\n", *profile)

	config, err := distconf.NewE(*profile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing configuration (%s): %v\n", *profile, err)
		os.Exit(1)
	}
	defer func() {
		_ = config.Close()
	}()

	printConfig(config)

	config.OnLiveConfUpdate(func(updates map[string]map[string]string) {
		fmt.Println("\n[Update Received] Configuration changed:")
		for section, kv := range updates {
			fmt.Printf("  [%s]\n", section)
			for k, v := range kv {
				fmt.Printf("    %s = %s\n", k, v)
			}
		}
	})

	fmt.Println("\nListening for updates... (Press Ctrl+C to exit)")
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	fmt.Println("\nShutting down...")
}

// -----------------------------------------------------------------------------

func printConfig(config *distconf.Config) {
	fmt.Println("\nCurrent Configuration:")

	livePtr := config.LiveConfig.Load()
	if livePtr == nil || len(*livePtr) == 0 {
		fmt.Println("  (Empty)")
		return
	}

	for section, kv := range *livePtr {
		fmt.Printf("  [%s]\n", section)
		for k, v := range kv {
			fmt.Printf("    %s = %s\n", k, v)
		}
	}
}
