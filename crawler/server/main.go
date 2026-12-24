// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"

	"cloud.google.com/go/storage"
	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/otelconnect"
	firebase "firebase.google.com/go/v4"
	"github.com/curioswitch/go-curiostack/server"
	"github.com/gocolly/colly/v2"
	"google.golang.org/genai"

	"github.com/curioswitch/cookchat/common/gemini"
	crawlerapi "github.com/curioswitch/cookchat/crawler/api/go"
	"github.com/curioswitch/cookchat/crawler/api/go/crawlerapiconnect"
	"github.com/curioswitch/cookchat/crawler/server/internal/config"
	cookpadrecipe "github.com/curioswitch/cookchat/crawler/server/internal/handler/cookpad/recipe"
	"github.com/curioswitch/cookchat/crawler/server/internal/handler/cookpad/user"
	"github.com/curioswitch/cookchat/crawler/server/internal/handler/recipe"
)

//go:embed conf/*.yaml
var confFiles embed.FS

func main() {
	conf, _ := fs.Sub(confFiles, "conf")
	os.Exit(server.Main(&config.Config{}, conf, setupServer))
}

func setupServer(ctx context.Context, conf *config.Config, s *server.Server) error {
	fbApp, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: conf.Google.Project})
	if err != nil {
		return fmt.Errorf("main: create firebase app: %w", err)
	}

	firestore, err := fbApp.Firestore(ctx)
	if err != nil {
		return fmt.Errorf("main: create firestore client: %w", err)
	}
	defer func() {
		if err := firestore.Close(); err != nil {
			slog.ErrorContext(ctx, "main: close firestore client", "error", err)
		}
	}()

	storage, err := storage.NewGRPCClient(ctx)
	if err != nil {
		return fmt.Errorf("main: create storage client: %w", err)
	}
	defer func() {
		if err := storage.Close(); err != nil {
			slog.ErrorContext(ctx, "main: close storage client", "error", err)
		}
	}()
	publicBucket := conf.Google.Project + "-public"

	interceptor, err := otelconnect.NewClientInterceptor()
	if err != nil {
		return fmt.Errorf("main: create connect client interceptor: %w", err)
	}
	crawlerClient := crawlerapiconnect.NewCrawlerServiceClient(
		connect.NewClient(connecthttp.NewTransport(http.DefaultClient, conf.Services.Crawler), interceptor),
	)

	baseCollector := colly.NewCollector(
		colly.UserAgent("CurioBot/0.1"),
	)

	sdk, err := genai.NewClient(ctx, &genai.ClientConfig{
		Backend:  genai.BackendVertexAI,
		Project:  conf.Google.Project,
		Location: "global",
	})
	if err != nil {
		return fmt.Errorf("creating genai client: %w", err)
	}
	genAI := gemini.NewClient(sdk, conf.Gemini)

	service := newCrawlerService(
		recipe.NewHandler(baseCollector, firestore, storage, genAI, publicBucket),
		cookpadrecipe.NewHandler(baseCollector, firestore, storage, genAI, publicBucket),
		user.NewHandler(baseCollector, crawlerClient),
	)
	s.AddConnectService(crawlerapiconnect.RegisterCrawlerServiceHandler, service)
	s.AddSampleRequests(
		crawlerapiconnect.CrawlerServiceCrawlRecipeProcedure,
		&crawlerapi.CrawlRecipeRequest{
			Url: "https://www.orangepage.net/recipes/300487",
		},
		&crawlerapi.CrawlRecipeRequest{
			Url: "https://delishkitchen.tv/recipes/144271072034816499",
		},
	)
	s.AddSampleRequests(
		crawlerapiconnect.CrawlerServiceCrawlCookpadRecipeProcedure,
		&crawlerapi.CrawlCookpadRecipeRequest{
			RecipeId: "24664122",
		},
	)
	s.AddSampleRequests(
		crawlerapiconnect.CrawlerServiceCrawlCookpadUserProcedure,
		&crawlerapi.CrawlCookpadUserRequest{
			UserId: "40054625",
		},
	)

	if err := s.Start(ctx); err != nil {
		return fmt.Errorf("main: start server: %w", err)
	}
	return nil
}
