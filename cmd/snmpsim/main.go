package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tffinder/snmp-model-simulator/internal/agent"
	"github.com/tffinder/snmp-model-simulator/internal/config"
	"github.com/tffinder/snmp-model-simulator/internal/model"
	"github.com/tffinder/snmp-model-simulator/internal/walk"
	"github.com/tffinder/snmp-model-simulator/internal/web"
)

var version = "dev"
var commit = "unknown"
var date = "unknown"

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func jsonOut(v any) error { e := json.NewEncoder(os.Stdout); e.SetIndent("", "  "); return e.Encode(v) }
func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
		args = args[1:]
	}
	switch cmd {
	case "version", "--version", "-version":
		fmt.Printf("snmpsim %s (%s, %s)\n", version, commit, date)
		return nil
	case "profiles":
		return jsonOut(model.Profiles())
	case "help", "-h", "--help":
		fmt.Println("snmpsim: SNMP device model simulator\n\nCommands: serve, profiles, validate, generate, walk-import, version\nRun snmpsim <command> -h for flags.")
		return nil
	case "generate":
		f := flag.NewFlagSet(cmd, flag.ContinueOnError)
		count := f.Int("count", 7, "number of devices (1..10000)")
		port := f.Int("base-port", 1161, "first UDP port")
		bind := f.String("bind", "0.0.0.0", "SNMP listen IP")
		output := f.String("output", "fleet.json", "output configuration file")
		profile := f.String("profile", "", "use a single profile for all devices")
		if err := f.Parse(args); err != nil {
			return err
		}
		c, err := config.Generate(*count, *port, *bind)
		if err != nil {
			return err
		}
		if *profile != "" {
			for j := range c.Devices {
				c.Devices[j].Profile = *profile
			}
			if err = c.Normalize(); err != nil {
				return err
			}
		}
		if err = config.Save(*output, c); err != nil {
			return err
		}
		fmt.Printf("Wrote %d devices to %s\n", len(c.Devices), *output)
		return nil
	case "walk-import":
		f := flag.NewFlagSet(cmd, flag.ContinueOnError)
		input := f.String("input", "", "numeric snmpwalk -On / snmprec file")
		output := f.String("output", "model.json", "output overrides JSON")
		if err := f.Parse(args); err != nil {
			return err
		}
		if *input == "" {
			return fmt.Errorf("-input is required")
		}
		values, err := walk.ParseFile(*input)
		if err != nil {
			return err
		}
		config.StringifyCounters(values)
		b, err := json.MarshalIndent(values, "", "  ")
		if err != nil {
			return err
		}
		if err = os.WriteFile(*output, append(b, 10), 0600); err != nil {
			return err
		}
		fmt.Printf("Imported %d OIDs into %s (use as device.overrides)\n", len(values), *output)
		return nil
	case "validate":
		f := flag.NewFlagSet(cmd, flag.ContinueOnError)
		path := f.String("config", "examples/lab.json", "configuration path")
		if err := f.Parse(args); err != nil {
			return err
		}
		c, err := config.Load(*path)
		if err != nil {
			return err
		}
		if err = validateModels(c, *path); err != nil {
			return err
		}
		fmt.Printf("Valid: %d devices\n", len(c.Devices))
		return nil
	case "serve":
		return serve(args)
	default:
		return fmt.Errorf("unknown command %q (run snmpsim help)", cmd)
	}
}
func validateModels(c config.Config, path string) error {
	for _, d := range c.Devices {
		if d.WalkFile != "" {
			p := d.WalkFile
			if !filepath.IsAbs(p) {
				p = filepath.Join(filepath.Dir(path), p)
			}
			values, err := walk.ParseFile(p)
			if err != nil {
				return err
			}
			d.Overrides = append(values, d.Overrides...)
		}
		if _, err := model.New(d, time.Now()); err != nil {
			return fmt.Errorf("%s: %w", d.ID, err)
		}
	}
	return nil
}
func serve(args []string) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	path := f.String("config", "", "configuration path (default: built-in 7-device lab; changes kept in memory)")
	httpAddr := f.String("http", "", "override HTTP address")
	if err := f.Parse(args); err != nil {
		return err
	}
	var c config.Config
	var err error
	if *path != "" {
		c, err = config.Load(*path)
	} else {
		c, err = config.Generate(7, 1161, "0.0.0.0")
	}
	if err != nil {
		return err
	}
	if *httpAddr != "" {
		c.HTTP = *httpAddr
	}
	if err = c.Normalize(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", c.HTTP)
	if err != nil {
		return fmt.Errorf("HTTP listen: %w", err)
	}
	defer listener.Close()
	m, err := agent.New(c, *path)
	if err != nil {
		return err
	}
	defer m.Close()
	srv := &http.Server{Handler: web.Handler(m, version, os.Getenv("SNMPSIM_API_TOKEN")), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	log.Printf("SNMP simulator %s ready; console http://%s; %d devices", version, c.HTTP, len(c.Devices))
	for _, d := range c.Devices {
		log.Printf("%s (%s) UDP %s enabled=%t", d.ID, d.Profile, d.Listen, !d.Disabled)
	}
	select {
	case err = <-done:
		if err != http.ErrServerClosed {
			return err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
	return nil
}
