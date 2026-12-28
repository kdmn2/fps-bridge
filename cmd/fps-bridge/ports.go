package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
)

// ports lists the source ports that can be downloaded, gets some, or updates those downloaded.
func ports(c *ctl.Controller, args []string) int {
	what := ""
	if len(args) > 0 {
		what = args[0]
	}
	if what != "" && what != "update" && what != "get" || what == "get" && len(args) < 2 || what != "get" && len(args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: fps-bridge ports [get <name>...|update]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	offers, err := c.PortOffers(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	var chosen []ctl.PortOffer
	switch what {
	case "":
		for _, o := range offers {
			state := "not downloaded"
			switch {
			case o.Now:
				state = "up to date"
			case o.Have != "":
				state = "update, here is " + o.Have
			}
			fmt.Printf("%-16s %-18s %-36s %6.1f MB  %s\n", config.GameTitle(o.Game), o.Port, o.Version, float64(o.Size)/1e6, state)
		}
		return 0
	case "update":
		for _, o := range offers {
			if o.Update() {
				chosen = append(chosen, o)
			}
		}
	case "get":
		for _, name := range args[1:] {
			n := len(chosen)
			for _, o := range offers {
				if strings.EqualFold(o.Port, name) || strings.EqualFold(o.Name, name) {
					chosen = append(chosen, o)
				}
			}
			if len(chosen) == n {
				fmt.Fprintf(os.Stderr, "no port %q in the list\n", name)
				return 1
			}
		}
	}
	code := 0
	for _, o := range chosen {
		if o.Now {
			fmt.Printf("%s %s is up to date\n", o.Port, o.Version)
			continue
		}
		st, err := c.GetPort(ctx, o, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", o.Port, err)
			code = 1
			continue
		}
		fmt.Printf("%s %s: downloaded %.1f of %.1f MB, %s\n", o.Port, o.Version, float64(st.Fetched)/1e6, float64(st.Size)/1e6, o.Path)
	}
	if len(chosen) == 0 {
		fmt.Println("Every downloaded port is up to date.")
	}
	return code
}
