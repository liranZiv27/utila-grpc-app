package main

import (
	"context"
	"testing"

	pb "github.com/liranZiv27/utila-grpc-app/proto/helloworld"
)

func TestSayHello(t *testing.T) {
	g := &greeter{hostname: "pod-a"}
	reply, err := g.SayHello(context.Background(), &pb.HelloRequest{Name: "Utila"})
	if err != nil {
		t.Fatal(err)
	}
	if reply.GetMessage() != "Hello Utila" || reply.GetServedBy() != "pod-a" {
		t.Fatalf("unexpected reply: %v", reply)
	}
}
