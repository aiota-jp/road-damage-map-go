// server は道路損傷マップのAPIを起動する。
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // 小さなコンテナでも日本時間を使えるようにする

	"douro-map/internal/detector"
	"douro-map/internal/photos"
	"douro-map/internal/server"
	"douro-map/internal/store"
)

const address = ":8000"

func main() {
	health := flag.Bool("health", false, "動いているサーバーの状態を確かめて終わる")
	flag.Parse()
	if *health {
		checkHealth()
		return
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	model, err := detector.New(
		env("ORT_LIB", "/usr/local/lib/libonnxruntime.so"), env("MODEL_PATH", "/models/demo.onnx"))
	if err != nil {
		return err
	}
	database, err := store.Open()
	if err != nil {
		return err
	}
	api := &server.Server{
		Detector: model,
		Store:    database,
		Photos: photos.Folders{
			photos.Samples: env("SAMPLES_DIR", "/samples"),
			photos.Own:     env("PHOTOS_DIR", "/photos"),
		},
	}
	httpServer := &http.Server{
		Addr: address, Handler: api.Handler(),
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
	}

	// 停止の合図を受けたら、処理中の解析が終わるのを待ってから止まる
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		limit, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		stopped <- httpServer.Shutdown(limit)
	}()

	log.Printf("起動しました %s（モデル: %s）", address, model.Version())
	if err := httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-stopped
}

// checkHealth はDockerの状態確認に使う。コンテナにcurlを入れずに済む。
func checkHealth() {
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Get("http://127.0.0.1" + address + "/api/health")
	if err != nil {
		log.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		log.Fatal(response.Status)
	}
}

func env(name, standard string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return standard
}
