package main

import (
	"fmt"
	"os"

	"mp4_to_estim_mp3/ee14filter"
)

func main() {
	if err := ee14filter.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(2)
	}
}