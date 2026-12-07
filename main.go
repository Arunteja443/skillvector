// Command skillvector serves the SkillVector learning-path planner.
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"skillvector/internal/agent"
	"skillvector/internal/skills"
	"skillvector/internal/store"
	"skillvector/internal/web"
)

// The official Proxify skill graph, unmodified, compiled into the binary.
//
//go:embed skills.json
var officialSkills []byte

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	addr := flag.String("addr", "127.0.0.1:8090", "address to listen on")
	dataDir := flag.String("data", "data", "directory for learner files")
	llmURL := flag.String("llm-url", env("LLM_BASE_URL", "http://127.0.0.1:11434/v1"), "OpenAI-compatible base URL; empty disables the LLM")
	llmModel := flag.String("llm-model", env("LLM_MODEL", "local"), "model name sent to the LLM endpoint")
	llmTimeout := flag.Duration("llm-timeout", 60*time.Second, "time limit for one LLM request")
	flag.Parse()

	graph, err := skills.Load(officialSkills)
	if err != nil {
		return err
	}
	st, err := store.Open(*dataDir)
	if err != nil {
		return err
	}
	faults := &agent.Injector{}
	srv := &web.Server{
		Graph: graph, Store: st, Faults: faults, Log: log,
		Agent: &agent.Strategist{
			Graph: graph, MaxTurns: 8, Budget: 2 * *llmTimeout,
			LLM: &agent.Client{
				BaseURL: *llmURL, Model: *llmModel,
				APIKey:  os.Getenv("LLM_API_KEY"), // from the environment only, so it never shows up in a process list
				HTTP:    &http.Client{Transport: faults},
				Timeout: *llmTimeout, Retries: 2, Backoff: 400 * time.Millisecond,
			},
		},
	}
	server := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      2**llmTimeout + 30*time.Second, // an agent answer may take the whole budget
		IdleTimeout:       time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	log.Info("listening", "url", "http://"+*addr, "data", *dataDir, "llm", *llmURL, "model", *llmModel)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}
