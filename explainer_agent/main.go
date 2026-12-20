package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/agent/workflowagents/loopagent"
	"google.golang.org/adk/v2/agent/workflowagents/sequentialagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/exitlooptool"
	"google.golang.org/genai"
)

// writer -> (critic -> reviser) x up to 3
// writer and reviser both save to "draft", critic saves to "feedback".
// {draft} and {feedback} in the instructions get filled from state by ADK.

// console joins every agent's text together, this shows who is talking
func announce(ctx agent.Context) (*genai.Content, error) {
	fmt.Printf("\n[%s] ", ctx.AgentName())
	return nil, nil
}

// models are bad at counting, so count in go before the critic runs
// and put it in state, the critic's instruction reads it as {word_count}
func countWords(ctx agent.Context) (*genai.Content, error) {
	draft, err := ctx.State().Get("draft")
	if err != nil {
		return nil, err
	}
	text, _ := draft.(string)
	return nil, ctx.State().Set("word_count", len(strings.Fields(text)))
}

func main() {
	ctx := context.Background()

	// retries on 429 (rate limit) and 503 (model busy), up to 5 tries with backoff
	clientCfg := &genai.ClientConfig{
		APIKey:      os.Getenv("GOOGLE_API_KEY"),
		HTTPOptions: genai.HTTPOptions{RetryOptions: &genai.HTTPRetryOptions{}},
	}

	m, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", clientCfg)
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	// stronger model for reviewing, also has its own free quota
	reviewModel, err := gemini.NewModel(ctx, "gemini-flash-latest", clientCfg)
	if err != nil {
		log.Fatalf("Failed to create review model: %v", err)
	}

	exitLoop, err := exitlooptool.New()
	if err != nil {
		log.Fatalf("Failed to create exit_loop tool: %v", err)
	}

	writer, err := llmagent.New(llmagent.Config{
		Name:        "writer",
		Model:       m,
		Description: "Writes the first draft.",
		Instruction: `Explain the topic the user gives you to a 10 year old.
Use short sentences, everyday words and one simple comparison to something a kid knows.
Maximum 80 words. Output only the explanation.`,
		OutputKey:            "draft",
		BeforeAgentCallbacks: []agent.BeforeAgentCallback{announce},
	})
	if err != nil {
		log.Fatalf("Failed to create writer: %v", err)
	}

	critic, err := llmagent.New(llmagent.Config{
		Name:        "critic",
		Model:       reviewModel,
		Description: "Reviews the draft.",
		Instruction: `You review explanations written for 10 year olds.

Draft:
{draft}

Word count: {word_count}

Check:
- 80 words or less
- scientifically correct; a simple comparison is fine but it must not teach something false
- every word is one a 10 year old knows
- has a comparison to something a kid knows
Be strict. Only if every check passes, call exit_loop.
Otherwise list at most 3 specific fixes, one per line. Don't rewrite the draft yourself.`,
		Tools:                []tool.Tool{exitLoop},
		OutputKey:            "feedback",
		BeforeAgentCallbacks: []agent.BeforeAgentCallback{announce, countWords},
	})
	if err != nil {
		log.Fatalf("Failed to create critic: %v", err)
	}

	reviser, err := llmagent.New(llmagent.Config{
		Name:        "reviser",
		Model:       m,
		Description: "Rewrites the draft using the feedback.",
		Instruction: `Rewrite this explanation for a 10 year old, applying the feedback.

Draft:
{draft}

Feedback:
{feedback}

Maximum 80 words. Output only the new explanation.`,
		OutputKey:            "draft",
		BeforeAgentCallbacks: []agent.BeforeAgentCallback{announce},
	})
	if err != nil {
		log.Fatalf("Failed to create reviser: %v", err)
	}

	// each round costs 2 requests, keep it low for the free tier
	refine, err := loopagent.New(loopagent.Config{
		AgentConfig: agent.Config{
			Name:        "refine_loop",
			Description: "Critic and reviser take turns until the critic is happy.",
			SubAgents:   []agent.Agent{critic, reviser},
		},
		MaxIterations: 3,
	})
	if err != nil {
		log.Fatalf("Failed to create loop: %v", err)
	}

	explainer, err := sequentialagent.New(sequentialagent.Config{
		AgentConfig: agent.Config{
			Name:        "explainer",
			Description: "Explains any topic simply enough for a 10 year old.",
			SubAgents:   []agent.Agent{writer, refine},
		},
	})
	if err != nil {
		log.Fatalf("Failed to create explainer: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(explainer),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
