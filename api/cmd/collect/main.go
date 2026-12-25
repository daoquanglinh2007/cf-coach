package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

func mustEnv(key string) string {
	value, exists := os.LookupEnv(key)
	if !exists || value == "" {
		slog.Error("environment variable not set", "key", key)
		os.Exit(1)
	}
	return value
}

func main() {
	perBand := flag.Int("per-band", 250, "max handles to take from each rating band")
	seed := flag.Uint64("seed", 1, "random seed for the shuffle (same seed = same sample)")
	dryRun := flag.Bool("dry-run", false, "print the plan and enqueue nothing")
	out := flag.String("out", "", "if set, write the chosen handles to this file, one per line")
	flag.Parse()

	if *perBand <= 0 {
		slog.Error("-per-band must be positive", "per_band", *perBand)
		os.Exit(2)
	}

	redisAddr := mustEnv("REDIS_ADDR")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx, redisAddr, *perBand, *seed, *dryRun, *out); err != nil {
		slog.Error("collect failed", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, redisAddr string, perBand int, seed uint64, dryRun bool, out string) error {
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr, ContextTimeoutEnabled: true})
	defer rdb.Close()
	if err := rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping redis: %w", err)
	}

	limiter := codeforces.NewRedisLimiter(rdb)
	cf := codeforces.NewClient("https://codeforces.com/api", limiter).WithHTTPTimeout(60 * time.Second)

	slog.Info("fetching rated users")
	users, err := cf.UserRatedList(ctx, true)
	if err != nil {
		return fmt.Errorf("fetch rated list: %w", err)
	}
	slog.Info("fetched rated users", "count", len(users))

	chosen, available := sample(users, perBand, seed)
	handles := flatten(chosen)
	printPlan(os.Stdout, chosen, available)

	if out != "" {
		if err := os.WriteFile(out, []byte(strings.Join(handles, "\n")+"\n"), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", out, err)
		}
		slog.Info("wrote handles", "file", out, "count", len(handles))
	}

	if dryRun {
		slog.Info("dry run: nothing enqueued")
		return nil
	}

	client := asynq.NewClientFromRedisClient(rdb)
	enqueued, skipped, err := enqueueAll(ctx, client, handles)
	slog.Info("enqueue finished", "enqueued", enqueued, "skipped", skipped)
	return err
}

func printPlan(w io.Writer, chosen map[int][]string, available map[int]int) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "band\tavailable\ttaken\t")
	total := 0
	for _, b := range slices.Sorted(maps.Keys(available)) {
		fmt.Fprintf(tw, "%s\t%d\t%d\t\n", bandLabel(b), available[b], len(chosen[b]))
		total += len(chosen[b])
	}
	fmt.Fprintf(tw, "total\t\t%d\t\n", total)
	tw.Flush()
}

func enqueueAll(ctx context.Context, client *asynq.Client, handles []string) (enqueued, skipped int, err error) {
	for i, h := range handles {
		task, err := tasks.NewSyncUserTask(h)
		if err != nil {
			return enqueued, skipped, fmt.Errorf("build task for %s: %w", h, err)
		}

		_, err = client.EnqueueContext(ctx, task,
			asynq.Queue(tasks.QueueLow),
			asynq.TaskID("collect:"+h),
		)
		switch {
		case errors.Is(err, asynq.ErrTaskIDConflict), errors.Is(err, asynq.ErrDuplicateTask):
			skipped++
		case err != nil:
			return enqueued, skipped, fmt.Errorf("enqueue %s: %w", h, err)
		default:
			enqueued++
		}

		if (i+1)%500 == 0 {
			slog.Info("progress", "done", i+1, "of", len(handles))
		}
	}
	return enqueued, skipped, nil
}
