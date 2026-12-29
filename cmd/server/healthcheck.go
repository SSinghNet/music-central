package main

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"os"
	"time"
)

const healthcheckTimeout = 3 * time.Second

func checkHealth(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+cmp.Or(os.Getenv("PORT"), "8082")+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server is not healthy: %s", resp.Status)
	}
	return nil
}
