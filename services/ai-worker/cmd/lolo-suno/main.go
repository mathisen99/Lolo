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
		if err := exec.Command("xdg-open", link).Start(); err != nil {
			fmt.Println("Open this Suno sign-in URL on the worker machine:", link)
		} else {
			fmt.Println("Opened Suno sign-in in your browser. Waiting for approval.")
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Connected.")
}
