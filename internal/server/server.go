package server

import (
	"fmt"
	"net/http"
	"time"

	_ "github.com/joho/godotenv/autoload"

	"full_card/internal/config"
	"full_card/internal/database"
	"full_card/internal/tax"
)

type Dependencies struct {
	Database  database.Service
	TaxEngine tax.Engine
}

type Server struct {
	port int
	cfg  config.Config

	taxEngine tax.Engine

	db database.Service
}

func NewServer(cfg config.Config, deps Dependencies) *http.Server {
	if deps.Database == nil {
		deps.Database = database.New()
	}
	if deps.TaxEngine == nil {
		deps.TaxEngine = tax.StarterEngine{}
	}
	newServer := &Server{
		port:      cfg.Port,
		cfg:       cfg,
		taxEngine: deps.TaxEngine,
		db:        deps.Database,
	}

	// Declare Server config
	server := &http.Server{
		Addr:         fmt.Sprintf(":%d", newServer.port),
		Handler:      newServer.Routes(),
		IdleTimeout:  time.Minute,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	return server
}
