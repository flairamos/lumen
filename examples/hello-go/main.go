// Package main is the Lumen demo workspace: a tiny Go program with a main
// function, a unit test and a benchmark, so the editor gutter markers and
// run/debug actions have something to show.
package main

import "fmt"

func main() {
	fmt.Println("hello from lumen:", Greet("world"))
}

// Greet returns a greeting for name.
func Greet(name string) string {
	return "hello, " + name
}

// Add adds two ints.
func Add(a, b int) int {
	return a + b
}
