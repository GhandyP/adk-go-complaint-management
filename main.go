package main

import (
	"context"
	"log"
	"os"

	"github.com/GhandyP/adk-go-enterprise-cookbook/internal/adkhelper"
)

func main() {
	if err := adkhelper.Run(
		context.Background(),
		os.Args[1:],
		"case_51_complaint_management",
		"A text-only starting point for complaint management.",
		"Draft a policy-aware response to the complaint text supplied by the user. Acknowledge concerns, avoid promises not supported by policy, identify missing facts, and recommend escalation when needed.",
	); err != nil {
		log.Fatal(err)
	}
}
