package main

import (
	"flag"
	"fmt"
	"github.com/scott4game/market-bridge/internal/config"
	"github.com/scott4game/market-bridge/internal/mcpaccess"
	"log"
	"time"
)

func mcpAdmin(cfg config.Server, args []string) {
	if len(args) == 0 {
		log.Fatal("usage: go-server admin mcp user|key|quota|usage|logs|active")
	}
	action := args[0]
	args = args[1:]
	if action == "user" || action == "key" || action == "quota" {
		if len(args) == 0 {
			log.Fatal("missing subcommand")
		}
		action += " " + args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet(action, flag.ExitOnError)
	user := fs.String("user", "", "business name")
	name := fs.String("name", "", "user or key name")
	id := fs.String("id", "", "key id")
	rpm := fs.Int("rpm", 0, "requests per minute")
	concurrent := fs.Int("concurrent", 0, "tool concurrency")
	since := fs.Duration("since", 30*24*time.Hour, "lookback")
	slow := fs.Int("slow-ms", 0, "minimum elapsed milliseconds")
	status := fs.String("status", "", "request status")
	fs.Parse(args)
	if fs.NArg() != 0 || *since <= 0 || *slow < 0 {
		log.Fatal("invalid MCP arguments")
	}
	db, err := mcpaccess.Open(cfg.DataDir, cfg.MCPLimits)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	switch action {
	case "key create":
		if *name == "" {
			*name = "default"
		}
		token, err := db.CreateKey(*user, *name)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(token)
	case "key list", "user list", "usage", "active", "logs":
		report, err := db.Report(action, *user, *status, *since, *slow)
		if err != nil {
			log.Fatal(err)
		}
		printJSON(report)
	default:
		if action == "user create" || action == "user enable" || action == "user disable" {
			*user = *name
		}
		if err := db.Change(action, *user, *id, *rpm, *concurrent); err != nil {
			log.Fatal(err)
		}
		fmt.Println("MCP configuration updated")
	}
}
