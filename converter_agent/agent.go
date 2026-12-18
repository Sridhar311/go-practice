package main

import (
	"context"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
)

type convertArgs struct {
	Value float64 `json:"value" jsonschema:"the number to convert"`
	From  string  `json:"from" jsonschema:"unit to convert from"`
	To    string  `json:"to" jsonschema:"unit to convert to"`
}

type convertResult struct {
	Value  float64 `json:"value,omitempty"`
	Unit   string  `json:"unit,omitempty"`
	Result string  `json:"result,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// in meters
var lengthUnits = map[string]float64{
	"meter":      1,
	"kilometer":  1000,
	"centimeter": 0.01,
	"millimeter": 0.001,
	"mile":       1609.344,
	"yard":       0.9144,
	"foot":       0.3048,
	"inch":       0.0254,
}

// in kg
var weightUnits = map[string]float64{
	"kilogram":  1,
	"gram":      0.001,
	"milligram": 0.000001,
	"tonne":     1000,
	"pound":     0.45359237,
	"ounce":     0.028349523125,
}

func unitNames(units map[string]float64) string {
	return strings.Join(slices.Sorted(maps.Keys(units)), ", ")
}

// length and weight are just a multiplier
func convertLinear(units map[string]float64, args convertArgs) convertResult {
	from, ok := units[args.From]
	if !ok {
		return convertResult{Error: fmt.Sprintf("unknown unit %q, supported: %s", args.From, unitNames(units))}
	}
	to, ok := units[args.To]
	if !ok {
		return convertResult{Error: fmt.Sprintf("unknown unit %q, supported: %s", args.To, unitNames(units))}
	}

	out := args.Value * from / to
	return convertResult{
		Value:  out,
		Unit:   args.To,
		Result: fmt.Sprintf("%g %s = %.4g %s", args.Value, args.From, out, args.To),
	}
}

func convertLength(_ agent.Context, args convertArgs) (convertResult, error) {
	return convertLinear(lengthUnits, args), nil
}

func convertWeight(_ agent.Context, args convertArgs) (convertResult, error) {
	return convertLinear(weightUnits, args), nil
}

// temperature needs offsets so convert via celsius
func convertTemperature(_ agent.Context, args convertArgs) (convertResult, error) {
	var c float64
	switch args.From {
	case "celsius":
		c = args.Value
	case "fahrenheit":
		c = (args.Value - 32) * 5 / 9
	case "kelvin":
		c = args.Value - 273.15
	default:
		return convertResult{Error: fmt.Sprintf("unknown unit %q, supported: celsius, fahrenheit, kelvin", args.From)}, nil
	}

	var out float64
	switch args.To {
	case "celsius":
		out = c
	case "fahrenheit":
		out = c*9/5 + 32
	case "kelvin":
		out = c + 273.15
	default:
		return convertResult{Error: fmt.Sprintf("unknown unit %q, supported: celsius, fahrenheit, kelvin", args.To)}, nil
	}

	return convertResult{
		Value:  out,
		Unit:   args.To,
		Result: fmt.Sprintf("%g %s = %.2f %s", args.Value, args.From, out, args.To),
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

	temperatureTool, err := functiontool.New(functiontool.Config{
		Name:        "convert_temperature",
		Description: "Converts a temperature. Units: celsius, fahrenheit, kelvin.",
	}, convertTemperature)
	if err != nil {
		log.Fatalf("Failed to create temperature tool: %v", err)
	}

	lengthTool, err := functiontool.New(functiontool.Config{
		Name:        "convert_length",
		Description: "Converts a length or distance. Units: " + unitNames(lengthUnits) + ".",
	}, convertLength)
	if err != nil {
		log.Fatalf("Failed to create length tool: %v", err)
	}

	weightTool, err := functiontool.New(functiontool.Config{
		Name:        "convert_weight",
		Description: "Converts a weight or mass. Units: " + unitNames(weightUnits) + ".",
	}, convertWeight)
	if err != nil {
		log.Fatalf("Failed to create weight tool: %v", err)
	}

	converterAgent, err := llmagent.New(llmagent.Config{
		Name:        "unit_converter_agent",
		Model:       model,
		Description: "Converts temperatures, lengths and weights between units.",
		Instruction: `You are a unit conversion assistant.
Use convert_temperature, convert_length or convert_weight for every conversion; never do the math yourself.
Pass unit names in lowercase singular form, e.g. "mile" rather than "Miles" or "mi".
If a tool returns an error, explain it to the user plainly.
Answer with the converted value, rounded sensibly.`,
		Tools: []tool.Tool{temperatureTool, lengthTool, weightTool},
	})
	if err != nil {
		log.Fatalf("Failed to create agent: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(converterAgent),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
