package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kodemillhq/simple-k8s/internal/api"
	"github.com/kodemillhq/simple-k8s/internal/audit"
	"github.com/kodemillhq/simple-k8s/internal/auth"
	"github.com/kodemillhq/simple-k8s/internal/config"
	"github.com/kodemillhq/simple-k8s/internal/gitops"
	"github.com/kodemillhq/simple-k8s/internal/k8s"
	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
	"github.com/kodemillhq/simple-k8s/internal/policy"
	"github.com/kodemillhq/simple-k8s/internal/store"
)

func main() {
	// `k8s-editor healthcheck` lets a shell-less container probe itself.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("config: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Postgres: long-term audit log only.
	pool, err := store.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database (audit store): %v", err)
	}
	defer pool.Close()
	migrationsDir := cfg.MigrationsDir
	if !filepath.IsAbs(migrationsDir) {
		if wd, err := os.Getwd(); err == nil {
			for _, c := range []string{filepath.Join(wd, migrationsDir), filepath.Join(wd, "backend", migrationsDir)} {
				if _, err := os.Stat(c); err == nil {
					migrationsDir = c
					break
				}
			}
		}
	}
	if err := store.Migrate(ctx, pool, migrationsDir); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	audits := audit.New(pool)

	// Home cluster: hosts the k8seditor.io CRDs (users, roles, repos, apps...).
	homeCfg, homeName, err := k8s.HomeConfig(cfg.Kubeconfig, cfg.HomeContext)
	if err != nil {
		log.Fatalf("home cluster config: %v", err)
	}
	st, err := kstore.New(homeCfg, cfg.Namespace)
	if err != nil {
		log.Fatalf("kstore: %v", err)
	}
	if err := st.Start(ctx, cfg.InstallCRDs); err != nil {
		log.Fatalf("home cluster %q: %v", homeName, err)
	}
	log.Printf("home cluster: %s (namespace %s)", homeName, cfg.Namespace)
	if err := auth.Seed(ctx, st); err != nil {
		log.Fatalf("seed: %v", err)
	}

	// First start: register the home cluster so the cluster pickers are not empty.
	if len(st.Clusters.List()) == 0 {
		ctxName := homeName
		if homeName == "in-cluster" {
			ctxName = "" // empty context = in-cluster service account
		}
		if _, err := st.Clusters.Create(ctx, kstore.Slug(homeName), models.ClusterSpec{
			Name: homeName, ContextName: ctxName, Description: "Home cluster (auto-registered)", IsActive: true,
		}); err != nil && !kstore.IsAlreadyExists(err) {
			log.Printf("auto-register home cluster: %v", err)
		} else {
			log.Printf("registered home cluster %q as a deployment target", homeName)
		}
	}

	// Target kubeconfig (for registered clusters). Home connection is independent of it.
	kubePath := cfg.Kubeconfig
	if v, ok := st.GetSetting(ctx, "kubeconfig_path"); ok && v != "" {
		kubePath = v
	}
	if kubePath == "" {
		kubePath = k8s.DefaultKubeconfigPath(os.Getenv("HOME"))
	}
	km, err := k8s.NewManager(kubePath)
	if err != nil {
		log.Printf("kubeconfig warning: %v (configure path in Settings)", err)
	}
	if km.KubeconfigPath() != "" {
		log.Printf("kubeconfig: %s (%d contexts)", km.KubeconfigPath(), len(km.ListContexts()))
	}

	authSvc := auth.NewService(st, cfg.JWTSecret)
	oidcProvider, err := auth.NewOIDC(ctx, cfg.OIDC, st, authSvc, cfg.CORSOrigin)
	if err != nil {
		log.Fatalf("oidc: %v", err)
	}
	policyEng := policy.NewEngine(st)
	ge := gitops.New(st, km, policyEng, audits, cfg.GitDir)
	go ge.Run(ctx)
	srv := api.NewServer(st, audits, authSvc, km, policyEng, oidcProvider, ge, cfg.CORSOrigin)

	srv.SetHome(homeName)
	km.SetRemoteLoader(srv.RemoteKubeconfig) // clusters added in the UI keep credentials in Secrets

	httpServer := &http.Server{Addr: cfg.ListenAddr, Handler: srv.Router(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(sctx)
	}()
	log.Printf("k8s-editor API listening on %s", cfg.ListenAddr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func healthcheck() int {
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host := addr
	if strings.HasPrefix(addr, ":") {
		host = "127.0.0.1" + addr
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + host + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "unhealthy:", err)
		return 1
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unhealthy: status", res.StatusCode)
		return 1
	}
	return 0
}
