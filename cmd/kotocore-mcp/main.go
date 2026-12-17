package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/jt-wang/kotocore/pkg/kotocore"
)

// kotocore-mcp runs a zero-dependency local KotoCore MCP Server over Stdio
// (default, for Claude Desktop / Cursor / OpenClaw) or Streamable-HTTP (--http).
func main() {
	kotocore.InitMobileMemoryBudget()
	dir := flag.String("dir", "", "optional WAL persistence directory (in-memory if empty)")
	httpAddr := flag.String("http", "", "optional HTTP bind address, e.g. 127.0.0.1:8742 (stdio if empty)")
	profile := flag.String("profile", "l3", "capability profile to advertise/enforce: l1 (context), l2 (live), l3 (co-agency)")
	flag.Parse()

	caps, err := kotocore.ParseProfile(*profile)
	if err != nil {
		log.Fatalf("invalid --profile: %v", err)
	}

	var store *kotocore.Store
	if *dir != "" {
		fs, err := kotocore.NewFileStorage(*dir)
		if err != nil {
			log.Fatalf("open storage: %v", err)
		}
		defer fs.Close()
		st, stats, err := kotocore.NewStoreWithStorage(fs)
		if err != nil {
			log.Fatalf("recover store: %v", err)
		}
		store = st
		fmt.Fprintf(os.Stderr, "kotocore-mcp: recovered %d records (skipped %d corrupt)\n",
			stats.RecoveredRecords, stats.CorruptLinesSkipped)
	} else {
		store = kotocore.NewStore()
	}
	store.SetCapabilities(caps)

	if *httpAddr != "" {
		mux := http.NewServeMux()
		mux.Handle("/mcp", store.MCPHTTPHandler())
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(kotocore.ABIInfoJSON()))
		})
		fmt.Fprintf(os.Stderr, "kotocore-mcp listening on http://%s/mcp\n", *httpAddr)
		log.Fatal(http.ListenAndServe(*httpAddr, mux))
	}

	if err := store.ServeMCPStdio(os.Stdin, os.Stdout); err != nil {
		log.Fatalf("stdio mcp: %v", err)
	}
}
