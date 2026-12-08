package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"main/tools"
	"net/http"
	"os"

	httphelper "github.com/zitadel/oidc/v3/pkg/http"
	"golang.org/x/oauth2"
)

func ConfigTrustedCertFiles() *tls.Config {

	// Create certificates store
	caCertPool := x509.NewCertPool()
	if tools.Cfg.Proxy.RootCA != "" {

		// Load root https certificate to trust
		caCert, err := os.ReadFile(tools.Cfg.Proxy.RootCA)
		if err != nil {
			fmt.Println("Fichier certificat https non chargé :", err)
		} else {
			caCertPool.AppendCertsFromPEM(caCert)
		}
	}
	// Config http client with this store
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    caCertPool,
		/* InsecureSkipVerify: true, */
	}
}

func LoadTrustedCertFiles(ctx context.Context) context.Context {

	// Config http client with this store
	customTransport := &http.Transport{
		TLSClientConfig: ConfigTrustedCertFiles(),
	}
	httphelper.DefaultHTTPClient.Transport = customTransport
	customClient := &http.Client{Transport: customTransport}

	// Return this client context
	return context.WithValue(ctx, oauth2.HTTPClient, customClient)
}
