package main

import (
	"context"
	"log"
	"os"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
)

func mustTool[A, R any](name, description string, fn functiontool.Func[A, R]) tool.Tool {
	t, err := functiontool.New(functiontool.Config{Name: name, Description: description}, fn)
	if err != nil {
		log.Fatalf("Failed to create tool %s: %v", name, err)
	}
	return t
}

func mustAgent(cfg llmagent.Config) agent.Agent {
	a, err := llmagent.New(cfg)
	if err != nil {
		log.Fatalf("Failed to create agent %s: %v", cfg.Name, err)
	}
	return a
}

func newTimeAgent(m model.LLM) agent.Agent {
	return mustAgent(llmagent.Config{
		Name:        "time_agent",
		Model:       m,
		Description: "Tells the current date and time in any city or timezone.",
		Instruction: `You tell the current time.
Map the city to its IANA timezone (Tokyo -> Asia/Tokyo) and call get_current_time.
Never guess the time. Reply with the time and timezone in one short sentence.
If the user asks about something other than time, hand it back to helpdesk.`,
		Tools: []tool.Tool{
			mustTool("get_current_time", "Returns the current date and time in the given IANA timezone.", currentTime),
		},
	})
}

func newConverterAgent(m model.LLM) agent.Agent {
	return mustAgent(llmagent.Config{
		Name:        "converter_agent",
		Model:       m,
		Description: "Converts temperatures, lengths/distances and weights between units.",
		Instruction: `You convert units. Always use a tool, never do the math yourself.
Pass unit names in lowercase singular form, e.g. "mile" not "Miles" or "mi".
Reply with the converted value, rounded sensibly.
If the user asks about something other than unit conversion, hand it back to helpdesk.`,
		Tools: []tool.Tool{
			mustTool("convert_temperature", "Converts a temperature. Units: celsius, fahrenheit, kelvin.", convertTemperature),
			mustTool("convert_length", "Converts a length or distance. Units: "+unitNames(lengthUnits)+".", convertLength),
			mustTool("convert_weight", "Converts a weight or mass. Units: "+unitNames(weightUnits)+".", convertWeight),
		},
	})
}

func main() {
	ctx := context.Background()

	m, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
		APIKey: os.Getenv("GOOGLE_API_KEY"),
	})
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	// no tools of its own, it only routes to the sub agents
	helpdesk := mustAgent(llmagent.Config{
		Name:        "helpdesk",
		Model:       m,
		Description: "Front desk that sends each question to the right specialist.",
		Instruction: `You are a helpdesk. You don't answer questions yourself.
Questions about the current time go to time_agent.
Unit conversions (temperature, distance, length, weight) go to converter_agent.
Greetings and "what can you do" you answer yourself in one or two sentences.
For anything else, say politely that you can only help with time and unit conversions.`,
		SubAgents: []agent.Agent{newTimeAgent(m), newConverterAgent(m)},
	})

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(helpdesk),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
