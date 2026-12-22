package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/genai"
)

// model only turns text into json, go does the saving and the maths

const csvFile = "expenses.csv"

var categories = []string{"food", "transport", "shopping", "bills", "entertainment", "health", "other"}

type expense struct {
	Item     string  `json:"item"`
	Amount   float64 `json:"amount"`
	Category string  `json:"category"`
}

type parsed struct {
	Expenses []expense `json:"expenses"`
}

// the model has to answer in exactly this shape
var schema = &genai.Schema{
	Type: genai.TypeObject,
	Properties: map[string]*genai.Schema{
		"expenses": {
			Type: genai.TypeArray,
			Items: &genai.Schema{
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"item":     {Type: genai.TypeString, Description: "what it was, short, lowercase"},
					"amount":   {Type: genai.TypeNumber, Description: "how much was spent"},
					"category": {Type: genai.TypeString, Enum: categories},
				},
				Required: []string{"item", "amount", "category"},
			},
		},
	},
	Required: []string{"expenses"},
}

func save(list []expense) error {
	_, err := os.Stat(csvFile)
	isNew := errors.Is(err, fs.ErrNotExist)

	f, err := os.OpenFile(csvFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	w := csv.NewWriter(f)
	if isNew {
		w.Write([]string{"date", "item", "category", "amount"})
	}
	today := time.Now().Format("2006-01-02")
	for _, e := range list {
		w.Write([]string{today, e.Item, e.Category, strconv.FormatFloat(e.Amount, 'f', 2, 64)})
	}
	w.Flush()
	return w.Error()
}

// totals per category for the current month
func monthSummary() (string, error) {
	f, err := os.Open(csvFile)
	if errors.Is(err, fs.ErrNotExist) {
		return "nothing saved yet", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()

	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return "", err
	}

	month := time.Now().Format("2006-01")
	totals := map[string]float64{}
	var all float64
	for _, r := range rows[1:] { // skip header
		if !strings.HasPrefix(r[0], month) {
			continue
		}
		amt, _ := strconv.ParseFloat(r[3], 64)
		totals[r[2]] += amt
		all += amt
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s so far:\n", time.Now().Format("January"))
	for _, c := range slices.Sorted(maps.Keys(totals)) {
		fmt.Fprintf(&b, "  %-14s %10.2f\n", c, totals[c])
	}
	fmt.Fprintf(&b, "  %-14s %10.2f", "total", all)
	return b.String(), nil
}

// swaps the model's json for a readable reply built in go
func handleJSON(_ agent.Context, resp *model.LLMResponse, err error) (*model.LLMResponse, error) {
	if err != nil || resp == nil || resp.Content == nil {
		return nil, nil
	}
	if resp.Partial { // half-finished json while streaming, don't show it
		resp.Content = nil
		return resp, nil
	}

	var text strings.Builder
	for _, p := range resp.Content.Parts {
		text.WriteString(p.Text)
	}

	var out parsed
	if err := json.Unmarshal([]byte(text.String()), &out); err != nil {
		return nil, fmt.Errorf("model gave bad json: %w", err)
	}

	var reply strings.Builder
	if len(out.Expenses) == 0 {
		reply.WriteString("No expenses in that. Try something like \"spent 250 on lunch\".\n\n")
	} else {
		if err := save(out.Expenses); err != nil {
			return nil, err
		}
		reply.WriteString("Saved:\n")
		for _, e := range out.Expenses {
			fmt.Fprintf(&reply, "  %-24s %-14s %10.2f\n", e.Item, e.Category, e.Amount)
		}
		reply.WriteString("\n")
	}

	summary, err := monthSummary()
	if err != nil {
		return nil, err
	}
	reply.WriteString(summary)

	resp.Content = genai.NewContentFromText(reply.String(), genai.RoleModel)
	return resp, nil
}

func main() {
	ctx := context.Background()

	m, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
		APIKey:      os.Getenv("GOOGLE_API_KEY"),
		HTTPOptions: genai.HTTPOptions{RetryOptions: &genai.HTTPRetryOptions{}},
	})
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	expenseAgent, err := llmagent.New(llmagent.Config{
		Name:        "expense_agent",
		Model:       m,
		Description: "Logs expenses from plain text and keeps monthly totals.",
		Instruction: `Pull every expense out of the user's latest message only; earlier ones are already saved.
Only include things they actually spent money on, with a clear amount.
"auto", "cab", "bus", "petrol" are transport. Groceries and restaurants are food. Rent, phone and electricity are bills.
If the message has no expenses (a greeting, a question), return an empty list.`,
		OutputSchema:        schema,
		AfterModelCallbacks: []llmagent.AfterModelCallback{handleJSON},
	})
	if err != nil {
		log.Fatalf("Failed to create agent: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(expenseAgent),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
