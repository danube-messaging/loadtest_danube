package runner

import (
	"fmt"

	danube "github.com/danube-messaging/danube-go"

	"github.com/danube-messaging/loadtest_danube/internal/config"
)

func buildClient(cfg config.DanubeConfig) (*danube.DanubeClient, error) {
	b := danube.NewClient().ServiceURL(cfg.ServiceURL)

	var err error
	if cfg.TLSCert != "" && cfg.TLSKey != "" {
		b, err = b.WithMTLS(cfg.TLSCA, cfg.TLSCert, cfg.TLSKey)
		if err != nil {
			return nil, fmt.Errorf("configure mTLS: %w", err)
		}
	} else if cfg.TLSCA != "" {
		b, err = b.WithTLS(cfg.TLSCA)
		if err != nil {
			return nil, fmt.Errorf("configure TLS: %w", err)
		}
	}

	if cfg.Token != "" {
		b = b.WithToken(cfg.Token)
	}

	return b.Build()
}

