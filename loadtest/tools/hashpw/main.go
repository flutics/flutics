package main

import (
	"context"
	"fmt"
	"os"

	"github.com/flutics/flutics/internal/auth"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: hashpw <password>")
		os.Exit(2)
	}
	h, err := auth.HashPassword(context.Background(), os.Args[1])
	if err != nil {
		panic(err)
	}
	fmt.Print(h)
}
