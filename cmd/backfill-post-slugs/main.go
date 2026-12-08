package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/hamsaya/backend/config"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/pkg/database"
)

const batchSize = 500

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load configuration: %v", err)
	}
	db, err := database.New(&cfg.Database)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE posts ADD COLUMN IF NOT EXISTS slug TEXT`); err != nil {
		log.Fatalf("ensure posts.slug exists (apply migration 20261208000001 first): %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `CREATE INDEX IF NOT EXISTS idx_posts_slug ON posts (slug) WHERE slug IS NOT NULL`); err != nil {
		log.Fatalf("ensure post slug index exists: %v", err)
	}

	updated := 0
	for {
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			log.Fatalf("begin backfill batch: %v", err)
		}
		rows, err := tx.Query(ctx, `
			SELECT id::text, title
			FROM posts
			WHERE slug IS NULL OR btrim(slug) = ''
			ORDER BY created_at, id
			LIMIT $1
			FOR UPDATE
		`, batchSize)
		if err != nil {
			_ = tx.Rollback(ctx)
			log.Fatalf("select posts missing slugs: %v", err)
		}
		type row struct {
			id    string
			title *string
		}
		batch := make([]row, 0, batchSize)
		for rows.Next() {
			var post row
			if err := rows.Scan(&post.id, &post.title); err != nil {
				rows.Close()
				_ = tx.Rollback(ctx)
				log.Fatalf("read post row: %v", err)
			}
			batch = append(batch, post)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			_ = tx.Rollback(ctx)
			log.Fatalf("iterate posts: %v", err)
		}
		rows.Close()
		if len(batch) == 0 {
			if err := tx.Commit(ctx); err != nil {
				log.Fatalf("finish empty batch: %v", err)
			}
			break
		}
		for _, post := range batch {
			slug := models.PublicPostSlug(post.id, post.title)
			if _, err := tx.Exec(ctx, `UPDATE posts SET slug = $2 WHERE id = $1 AND (slug IS NULL OR btrim(slug) = '')`, post.id, slug); err != nil {
				_ = tx.Rollback(ctx)
				log.Fatalf("write slug for post %s: %v", post.id, err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			log.Fatalf("commit backfill batch: %v", err)
		}
		updated += len(batch)
		fmt.Printf("Backfilled %d posts so far\n", updated)
	}
	var remaining int64
	if err := db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM posts WHERE slug IS NULL OR btrim(slug) = ''`).Scan(&remaining); err != nil {
		log.Fatalf("verify backfill: %v", err)
	}
	fmt.Printf("Done. Added slugs to %d posts; %d posts remain without a slug.\n", updated, remaining)
}
