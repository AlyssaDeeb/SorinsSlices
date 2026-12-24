// Command slices is the customer's order builder, and the restaurant's
// commands for moving an order forward.
//
//	slices                    build an order
//	slices kitchen list       every order that's been sent in
//	slices kitchen start ID   move one forward: start, ready or delivered
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/builder"
)

func main() {
	home, _ := os.UserHomeDir()
	service := flag.String("service", "http://localhost:8080", "where the order service is")
	draft := flag.String("draft", filepath.Join(home, ".slices", "draft.json"), "where the order being built is saved")
	timeout := flag.Duration("timeout", 5*time.Second, "how long to wait for the order service")
	flag.Parse()

	ctx := context.Background()
	client := builder.NewClient(*service, *timeout)

	if flag.Arg(0) == "kitchen" {
		out, err := builder.Kitchen(ctx, client, flag.Args()[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(out)
		return
	}

	b, hello, err := builder.Open(ctx, client, *draft)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print("Sorin's Slices\n", hello)
	in := bufio.NewScanner(os.Stdin)
	for fmt.Print("> "); in.Scan(); fmt.Print("> ") {
		switch strings.ToLower(strings.TrimSpace(in.Text())) {
		case "quit", "exit", "q":
			fmt.Println("Your order is saved.")
			return
		}
		fmt.Print(b.Run(ctx, in.Text()))
	}
	fmt.Println()
}
