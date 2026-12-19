package main

import (
	"time"

	"google.golang.org/adk/v2/agent"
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
		return currentTimeResult{Error: "unknown timezone " + args.Timezone + "; use an IANA name like Asia/Tokyo"}, nil
	}
	now := time.Now().In(loc)
	return currentTimeResult{
		Timezone: loc.String(),
		Time:     now.Format("Monday, 2 January 2006, 15:04:05 MST"),
		Offset:   now.Format("-07:00"),
	}, nil
}
