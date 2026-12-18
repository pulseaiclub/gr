package gr_test

import (
	"context"
	"fmt"

	"github.com/pulseaiclub/gr"
)

func ExampleShell() {
	shell := gr.New()
	defer shell.Close()

	result, err := shell.Run(context.Background(), gr.RunOptions{
		Command: `printf 'native shell\n'`,
	})
	if err != nil {
		panic(err)
	}
	fmt.Print(result.Output)
	// Output: native shell
}
