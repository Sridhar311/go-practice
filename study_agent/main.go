package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/agenttool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
)

// tutor chats with the user. when a quiz is wanted it calls quiz_writer,
// which is a whole agent used as a tool. the answers never reach the tutor:
// an after-tool callback keeps them in state and go does the grading.

const letters = "ABCD"

type question struct {
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	Answer      int      `json:"answer_index"`
	Explanation string   `json:"explanation"`
}

var quizInput = &genai.Schema{
	Type: genai.TypeObject,
	Properties: map[string]*genai.Schema{
		"topic": {Type: genai.TypeString, Description: "what the quiz is about"},
		"count": {Type: genai.TypeNumber, Description: "number of questions, 1 to 5"},
	},
	Required: []string{"topic", "count"},
}

var quizOutput = &genai.Schema{
	Type: genai.TypeObject,
	Properties: map[string]*genai.Schema{
		"questions": {
			Type: genai.TypeArray,
			Items: &genai.Schema{
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"question":     {Type: genai.TypeString},
					"options":      {Type: genai.TypeArray, Items: &genai.Schema{Type: genai.TypeString}},
					"answer_index": {Type: genai.TypeNumber, Description: "0-3, index of the correct option"},
					"explanation":  {Type: genai.TypeString, Description: "one sentence on why it's right"},
				},
				Required: []string{"question", "options", "answer_index", "explanation"},
			},
		},
	},
	Required: []string{"questions"},
}

// state can hold the quiz as []question or as plain json-ish maps, this handles both
func loadQuiz(ctx agent.Context) ([]question, error) {
	v, err := ctx.State().Get("quiz")
	if errors.Is(err, session.ErrStateKeyNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var qs []question
	return qs, json.Unmarshal(b, &qs)
}

// after quiz_writer runs: save the full quiz, give the tutor a copy without answers
func hideAnswers(ctx agent.Context, t tool.Tool, _, result map[string]any, err error) (map[string]any, error) {
	if t.Name() != "quiz_writer" {
		return nil, nil
	}
	if err != nil {
		log.Printf("quiz_writer failed: %v", err)
		return nil, nil
	}
	b, _ := json.Marshal(result["questions"])
	var all []question
	json.Unmarshal(b, &all)
	var qs []question
	for _, q := range all { // drop anything the model got wrong shape-wise
		if len(q.Options) == 4 && q.Answer >= 0 && q.Answer < 4 {
			qs = append(qs, q)
		}
	}
	if len(qs) == 0 {
		return map[string]any{"error": "quiz writer returned nothing usable, try again"}, nil
	}
	if err := ctx.State().Set("quiz", qs); err != nil {
		return nil, err
	}

	var shown []map[string]any
	for _, q := range qs {
		opts := make([]string, len(q.Options))
		for i, o := range q.Options {
			opts[i] = fmt.Sprintf("%c) %s", letters[i], o)
		}
		shown = append(shown, map[string]any{"question": q.Question, "options": opts})
	}
	return map[string]any{"questions": shown}, nil
}

type answersArgs struct {
	Answers []string `json:"answers" jsonschema:"the user's answers in question order, one letter A-D each"`
}

type checkResult struct {
	Results []string `json:"results"`
	Score   string   `json:"score"`
	Overall string   `json:"overall"`
	Error   string   `json:"error,omitempty"`
}

func checkAnswers(ctx agent.Context, args answersArgs) (checkResult, error) {
	qs, err := loadQuiz(ctx)
	if err != nil {
		return checkResult{}, err
	}
	if len(qs) == 0 {
		return checkResult{Error: "there's no quiz to check, make one first"}, nil
	}
	if len(args.Answers) != len(qs) {
		return checkResult{Error: fmt.Sprintf("need %d answers, got %d", len(qs), len(args.Answers))}, nil
	}

	right := 0
	var results []string
	for i, q := range qs {
		got := -1
		if a := strings.ToUpper(strings.TrimSpace(args.Answers[i])); a != "" {
			got = strings.IndexByte(letters, a[0])
		}
		want := letters[q.Answer]
		if got == q.Answer {
			right++
			results = append(results, fmt.Sprintf("Q%d correct (%c). %s", i+1, want, q.Explanation))
		} else {
			results = append(results, fmt.Sprintf("Q%d wrong, answer was %c. %s", i+1, want, q.Explanation))
		}
	}

	// running score across every quiz this session
	correct, _ := ctx.State().Get("correct")
	total, _ := ctx.State().Get("total")
	c := toInt(correct) + right
	t := toInt(total) + len(qs)
	ctx.State().Set("correct", c)
	ctx.State().Set("total", t)
	ctx.State().Set("quiz", []question{}) // can't grade the same quiz twice

	return checkResult{
		Results: results,
		Score:   fmt.Sprintf("%d/%d", right, len(qs)),
		Overall: fmt.Sprintf("%d/%d this session", c, t),
	}, nil
}

func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

func main() {
	ctx := context.Background()

	m, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
		APIKey: os.Getenv("GOOGLE_API_KEY"),
		// google's servers get busy (503), so retry more than the default 5 times
		HTTPOptions: genai.HTTPOptions{RetryOptions: &genai.HTTPRetryOptions{Attempts: genai.Ptr[int32](8)}},
	})
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	quizWriter, err := llmagent.New(llmagent.Config{
		Name:        "quiz_writer",
		Model:       m,
		Description: "Writes a multiple choice quiz on a topic. Input: topic and count.",
		Instruction: `Write a multiple choice quiz on the topic with the requested number of questions (max 5).
Each question has exactly 4 options, only one correct. Mix up where the correct answer is.
Make wrong options believable, not silly. Questions should test understanding, not trivia.`,
		InputSchema:  quizInput,
		OutputSchema: quizOutput,
	})
	if err != nil {
		log.Fatalf("Failed to create quiz writer: %v", err)
	}

	check, err := functiontool.New(functiontool.Config{
		Name:        "check_answers",
		Description: "Grades the user's answers to the current quiz and updates their score.",
	}, checkAnswers)
	if err != nil {
		log.Fatalf("Failed to create check_answers: %v", err)
	}

	tutor, err := llmagent.New(llmagent.Config{
		Name:        "study_buddy",
		Model:       m,
		Description: "A friendly tutor that explains topics and quizzes the user.",
		Instruction: `You are a friendly study buddy for a beginner.
Explain things simply with short examples when asked.
When the user wants a quiz, call quiz_writer with the topic and a count (default 3).
Show the questions exactly as returned, with their lettered options, and ask the user to reply with their answers like "A C B".
You don't know the right answers, so never guess or hint at them.
When the user replies with answers, call check_answers, then show each result and the score.
Offer to explain anything they got wrong.
If quiz_writer returns an error, say the quiz couldn't be made right now and ask them to request it again.`,
		Tools:              []tool.Tool{agenttool.New(quizWriter, nil), check},
		AfterToolCallbacks: []llmagent.AfterToolCallback{hideAnswers},
	})
	if err != nil {
		log.Fatalf("Failed to create tutor: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(tutor),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
