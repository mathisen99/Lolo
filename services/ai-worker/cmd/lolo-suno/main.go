// lolo-suno opens Suno's sign-in and grants the local IRC workers access to music creation.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"lolo.local/ai-worker/internal/features/suno"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	err := suno.Connect(ctx, func(link string) {
		fmt.Println("Open this Suno sign-in URL in a browser on the worker machine:", link)
		cmd := exec.CommandContext(ctx, "xdg-open", link)
		if cmd.Start() == nil {
			go func() { _ = cmd.Wait() }()
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Connected.")
}
