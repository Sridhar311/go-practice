package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/agent/workflowagents/parallelagent"
	"google.golang.org/adk/v2/agent/workflowagents/sequentialagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/genai"
)

// (sights | food | packing) all at once -> planner
// experts save notes to state instead of printing them, planner reads all three

// parallel experts printing at the same time comes out mixed up in the console,
// so save the full reply to state and hide it. partial = streaming chunk, skip those.
func saveQuietly(key string) llmagent.AfterModelCallback {
	return func(ctx agent.Context, resp *model.LLMResponse, err error) (*model.LLMResponse, error) {
		if err != nil || resp == nil || resp.Content == nil {
			return nil, nil
		}
		if !resp.Partial {
			var text strings.Builder
			for _, p := range resp.Content.Parts {
				text.WriteString(p.Text)
			}
			if err := ctx.State().Set(key, text.String()); err != nil {
				return nil, err
			}
			fmt.Printf("\n  %s done", ctx.AgentName())
		}
		resp.Content = nil
		return resp, nil
	}
}

func expert(m model.LLM, name, key, task string) agent.Agent {
	a, err := llmagent.New(llmagent.Config{
		Name:        name,
		Model:       m,
		Description: task,
		Instruction: task + `
The user's message says where they are going, when, and for how long.
Give at most 6 bullet points, one short line each. No intro, no outro.`,
		AfterModelCallbacks: []llmagent.AfterModelCallback{saveQuietly(key)},
	})
	if err != nil {
		log.Fatalf("Failed to create %s: %v", name, err)
	}
	return a
}

func main() {
	ctx := context.Background()

	// retries on 429 (rate limit) and 503 (model busy)
	clientCfg := &genai.ClientConfig{
		APIKey:      os.Getenv("GOOGLE_API_KEY"),
		HTTPOptions: genai.HTTPOptions{RetryOptions: &genai.HTTPRetryOptions{}},
	}

	fast, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", clientCfg)
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}
	// planning needs more thinking than listing, and it has its own quota
	smart, err := gemini.NewModel(ctx, "gemini-flash-latest", clientCfg)
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	experts, err := parallelagent.New(parallelagent.Config{
		AgentConfig: agent.Config{
			Name:        "experts",
			Description: "Researches sights, food and packing at the same time.",
			SubAgents: []agent.Agent{
				expert(fast, "sights_expert", "sights", "List the must-see places and things to do, with the area of the city each one is in."),
				expert(fast, "food_expert", "food", "List local dishes to try, and the best meal (breakfast, lunch, dinner, snack) for each."),
				expert(fast, "packing_expert", "packing", "List what to pack for the usual weather at that time of year and local customs."),
			},
		},
	})
	if err != nil {
		log.Fatalf("Failed to create experts: %v", err)
	}

	planner, err := llmagent.New(llmagent.Config{
		Name:        "planner",
		Model:       smart,
		Description: "Turns the experts' notes into a day by day plan.",
		Instruction: `Make a day by day plan for the trip the user asked about, using these notes.

Sights:
{sights}

Food:
{food}

Packing:
{packing}

Rules:
- One heading per day, then Morning, Afternoon and Evening, each one short line in your own words.
- Put places in the same area on the same day so there's little travel.
- Fit food in at the right meal: breakfast or lunch in the morning/afternoon, dinner in the evening.
- Use each place and dish at most once.
- End with one "Pack:" line.
- If the trip is longer than 5 days, plan 5 and say the rest are free days.`,
		BeforeAgentCallbacks: []agent.BeforeAgentCallback{func(agent.Context) (*genai.Content, error) {
			fmt.Print("\n\n")
			return nil, nil
		}},
	})
	if err != nil {
		log.Fatalf("Failed to create planner: %v", err)
	}

	trip, err := sequentialagent.New(sequentialagent.Config{
		AgentConfig: agent.Config{
			Name:        "trip_planner",
			Description: "Plans a trip: experts research in parallel, then a planner writes the plan.",
			SubAgents:   []agent.Agent{experts, planner},
		},
	})
	if err != nil {
		log.Fatalf("Failed to create trip planner: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(trip),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
