package main

import (
    "context"
    "log"
    "os"
    "time"

    "google.golang.org/adk/v2/agent"
    "google.golang.org/adk/v2/agent/llmagent"
    "google.golang.org/adk/v2/cmd/launcher"
    "google.golang.org/adk/v2/cmd/launcher/full"
    "google.golang.org/adk/v2/model/gemini"
    "google.golang.org/adk/v2/tool"
    "google.golang.org/adk/v2/tool/functiontool"
    "google.golang.org/genai"
)

type currentTimeArgs struct {
    Timezone string `json:"timezone" jsonschema:"IANA timezone name, e.g. Asia/Tokyo, Europe/London, America/New_York"`
}

type currentTimeResult struct {
    Timezone string `json:"timezone,omitempty"`
    Time     string `json:"time,omitempty"`
    Offset   string `json:"utc_offset,omitempty"`
    Error    string `json:"error,omitempty"`
}

func currentTime(_ agent.Context, args currentTimeArgs) (currentTimeResult, error) {
    loc, err := time.LoadLocation(args.Timezone)
    if err != nil {
        // send it back to the model so it can retry
        return currentTimeResult{Error: "unknown timezone " + args.Timezone + "; use an IANA name like Asia/Tokyo"}, nil
    }
    now := time.Now().In(loc)
    return currentTimeResult{
        Timezone: loc.String(),
        Time:     now.Format("Monday, 2 January 2006, 15:04:05 MST"),
        Offset:   now.Format("-07:00"),
    }, nil
}

func main() {
    ctx := context.Background()

    model, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
        APIKey: os.Getenv("GOOGLE_API_KEY"),
    })
    if err != nil {
        log.Fatalf("Failed to create model: %v", err)
    }

    timeTool, err := functiontool.New(functiontool.Config{
        Name:        "get_current_time",
        Description: "Returns the current date and time in the given IANA timezone.",
    }, currentTime)
    if err != nil {
        log.Fatalf("Failed to create tool: %v", err)
    }

    timeAgent, err := llmagent.New(llmagent.Config{
        Name:        "hello_time_agent",
        Model:       model,
        Description: "Tells the current time in a specified city.",
        Instruction: `You are a time assistant.
					When the user asks for the current time in a city:
					1. Identify the requested city.
					2. Map it to its IANA timezone name (e.g. Tokyo -> Asia/Tokyo).
					3. Call get_current_time with that timezone.
					4. Return the time and timezone clearly.
					5. Never guess the current time; always use the tool.`,
        Tools: []tool.Tool{
            timeTool,
        },
    })
    if err != nil {
        log.Fatalf("Failed to create agent: %v", err)
    }

    config := &launcher.Config{
        AgentLoader: agent.NewSingleLoader(timeAgent),
    }

    l := full.NewLauncher()
    if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
        log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
    }
}