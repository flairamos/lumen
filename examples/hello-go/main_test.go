package main

import (
	"fmt"
	"testing"
)

func TestGreet(t *testing.T) {
	if got := Greet("lumen"); got != "hello, lumen" {
		t.Fatalf("Greet = %q", got)
	}
}

func BenchmarkAdd(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = Add(i, 1)
	}
}

func Test1(t *testing.T) {
	fmt.Println("你好")
}
