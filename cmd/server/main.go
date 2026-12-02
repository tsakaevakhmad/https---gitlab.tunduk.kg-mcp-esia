// Команда server — MCP-сервер, через который агенты Kyzmat AI работают с вашей системой.
// Настройки — переменные окружения (см. README).
//
//	server        — запуск
//	server roles  — роли Kyzmat AI (нужны KYZMAT_URL и KYZMAT_INTEGRATION_KEY): из них выбирают ALLOWED_ROLES
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/app"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/kyzmat"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "roles" {
		os.Exit(listRoles())
	}
	// Run запускает модули, ждёт SIGINT/SIGTERM и аккуратно всё останавливает.
	fx.New(app.Module).Run()
}

func listRoles() int {
	cfg := &config.Config{
		KyzmatURL:      strings.TrimRight(os.Getenv("KYZMAT_URL"), "/"),
		IntegrationKey: os.Getenv("KYZMAT_INTEGRATION_KEY"),
	}
	allowed := map[string]bool{}
	for id := range strings.SplitSeq(os.Getenv("ALLOWED_ROLES"), ",") {
		allowed[strings.TrimSpace(id)] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := kyzmat.NewRoles(cfg).List(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("id\tдопущена\tроль")
	for _, r := range list {
		mark := ""
		if allowed[r.ID] || allowed[config.AnyRole] {
			mark = "да"
		}
		line := r.ID + "\t" + mark + "\t" + r.Name
		if r.Description != "" {
			line += " — " + r.Description
		}
		fmt.Println(line)
	}
	return 0
}
