package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"google.golang.org/adk/v2/agent"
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
