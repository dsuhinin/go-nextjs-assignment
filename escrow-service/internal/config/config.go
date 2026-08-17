// Package config loads the service configuration from environment variables.
package config

import (
	"time"

	"github.com/caarlos0/env/v11"
)

// envProduction is the APP_ENV value that denotes the production environment.
const envProduction = "production"

// Config holds all runtime settings, populated from the environment.
type Config struct {
	SupabaseURL string `env:"NEXT_PUBLIC_SUPABASE_URL,required"`
	SupabaseKey string `env:"SUPABASE_SERVICE_ROLE_KEY,required"`
	Port        string `env:"PORT" envDefault:"4001"`
	AppEnv      string `env:"APP_ENV" envDefault:"production"`
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`
	LogFormat   string `env:"LOG_FORMAT" envDefault:"json"`

	// HTTP server timeouts.
	ReadHeaderTimeout time.Duration `env:"READ_HEADER_TIMEOUT" envDefault:"5s"`
	ReadTimeout       time.Duration `env:"READ_TIMEOUT" envDefault:"10s"`
	WriteTimeout      time.Duration `env:"WRITE_TIMEOUT" envDefault:"15s"`
	IdleTimeout       time.Duration `env:"IDLE_TIMEOUT" envDefault:"60s"`

	// ShutdownTimeout bounds how long we wait for in-flight requests to drain.
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"15s"`
}

// Load reads and validates the configuration from the environment. Missing
// required variables produce an error.
func Load() (Config, error) {
	var c Config
	if err := env.Parse(&c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// IsProductionENV reports whether the service runs in the production environment.
func (c Config) IsProductionENV() bool {
	return c.AppEnv == envProduction
}
