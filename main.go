package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"light-book/internal/catalog"
	"light-book/internal/database"
	"light-book/internal/httpapi"
	"light-book/internal/reader"
	"light-book/internal/sourcehealth"
	"light-book/web"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	var err error
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		addr := env("LIGHTBOOK_ADDR", defaultAddress)
		if err = validateLocalAddress(addr); err == nil {
			err = checkHealth("http://" + addr + "/api/v1/health")
		}
	} else {
		err = run()
	}
	if err != nil {
		slog.Error("服务退出", "error", err)
		os.Exit(1)
	}
}

func checkHealth(endpoint string) error {
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(endpoint)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("健康检查返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func run() error {
	addr := env("LIGHTBOOK_ADDR", defaultAddress)
	adminPassword := os.Getenv("LIGHTBOOK_ADMIN_PASSWORD")
	if err := validateLocalAddress(addr); err != nil {
		return err
	}

	dbFile := env("LIGHTBOOK_DB_FILE", filepath.Join("data", "lightbook.db"))
	db, err := database.Open(dbFile)
	if err != nil {
		return err
	}
	defer db.Close()
	store, err := catalog.Open(db)
	if err != nil {
		return err
	}
	accounts, err := reader.Open(db)
	if err != nil {
		return err
	}
	adminSessions, err := database.OpenAdminSessions(db, adminPassword)
	if err != nil {
		return err
	}
	if dbFile != "" && dbFile != ":memory:" {
		readDB, err := database.OpenReadOnly(dbFile)
		if err != nil {
			slog.Warn("打开只读 SQLite 连接失败，回退至单连接模式", "error", err)
		} else {
			defer readDB.Close()
			accounts.SetReadDB(readDB)
			adminSessions.SetReadDB(readDB)
		}
	}
	syncer := catalog.NewSyncer(store)
	engine := reader.NewEngine(store)
	checks := sourcehealth.New(store, engine.ProbeSource)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	reqCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	streamCtx, cancelStreams := context.WithCancel(context.Background())
	defer cancelStreams()
	handler := httpapi.WithShutdownContext(
		localIngress(httpapi.NewWithSourceHealth(store, syncer, accounts, web.Assets(), adminPassword, engine, checks, adminSessions)),
		streamCtx,
	)
	server := &http.Server{
		Addr: addr, Handler: handler,
		BaseContext:       func(net.Listener) context.Context { return reqCtx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second,
		WriteTimeout: 75 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	server.RegisterOnShutdown(cancelStreams)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	reviewsDone := make(chan struct{})
	startupDone := make(chan struct{})
	go func() {
		defer close(reviewsDone)
		checks.Run(ctx)
	}()
	if !strings.EqualFold(os.Getenv("LIGHTBOOK_BOOTSTRAP"), "false") && store.SyncState().LastSuccess == nil {
		go func() {
			defer close(startupDone)
			result, err := syncer.Run(ctx)
			if err != nil && !errors.Is(err, catalog.ErrBusy) {
				slog.Warn("首次书源同步失败", "error", err)
			}
			if err == nil {
				slog.Info("首次书源同步完成", "sources", result.Count)
			}
		}()
	} else {
		close(startupDone)
	}
	defer func() {
		stop()
		cancelRequests()
		waitBackground(5*time.Second, startupDone, reviewsDone)
	}()

	d := make(chan error, 1)
	go func() { d <- server.Serve(l) }()
	slog.Info("LightBook 已启动", "address", l.Addr().String(), "database", dbFile, "admin_configured", adminPassword != "")
	select {
	case err := <-d:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		cancelStreams()
		timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := server.Shutdown(timeout)
		if err != nil {
			cancelRequests()
			_ = server.Close()
		}
		return err
	}
}

func waitBackground(limit time.Duration, done ...<-chan struct{}) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for _, ch := range done {
		select {
		case <-ch:
		case <-timer.C:
			slog.Warn("等待后台任务退出超时")
			return
		}
	}
}
