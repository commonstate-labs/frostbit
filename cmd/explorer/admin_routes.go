package main

import (
	"fmt"
	"net/http"
	"strings"
)

func validateExplorerAdminListenAddress(addr string) error {
	if addr = strings.TrimSpace(addr); addr != "" && !isLoopbackListenAddress(addr) {
		return fmt.Errorf("Explorer admin listener %q must bind to loopback; use an SSH tunnel for remote operations", addr)
	}
	return nil
}

                                                                              
                                                                             
                                                                    
func registerExplorerAdminRoutes(mux *http.ServeMux, srv *server) {
	mux.HandleFunc("/api/node/pause", srv.handleNodePause)
	mux.HandleFunc("/api/node/diagnostics", srv.handleNodeDiagnostics)
	mux.HandleFunc("/api/node/details", srv.handleNodeDetails)
	mux.HandleFunc("/api/pendingblocks", srv.handlePendingBlocks)
	mux.HandleFunc("/api/simulator/config", srv.handleSimulatorConfig)
	mux.HandleFunc("/api/metrics", srv.handleMetrics)
	registerExplorerAdminOrderBookRoutes(mux, srv)
}
