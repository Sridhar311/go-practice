package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/glebarez/sqlite"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/memory"
	"google.golang.org/adk/v2/memory/sqlitememory"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/database"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/adk/v2/tool/loadmemorytool"
	"google.golang.org/genai"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// two kinds of remembering, both saved in assistant.db:
//   - facts: "user:" state, short things it should always know (name, goals)
//   - memory: every past conversation, searched only when needed

const dbFile = "assistant.db"

// "user:" keys belong to the user, not the session, so a new run still sees them.
// one key per fact: the model saves several facts at once and adk runs those
// calls in parallel, so a single shared key lost all but the last one.
const factPrefix = "user:fact:"

type factArgs struct {
	Fact string `json:"fact" jsonschema:"one short fact about the user, e.g. 'name is Sridhar'"`
}

type factResult struct {
	Message string `json:"message"`
}

// state has no delete, so a forgotten fact is stored as ""
func listFacts(state session.ReadonlyState) []string {
	var facts []string
	for k, v := range state.All() {
		if f, _ := v.(string); strings.HasPrefix(k, factPrefix) && f != "" {
			facts = append(facts, f)
		}
	}
	slices.Sort(facts)
	return facts
}

func rememberFact(ctx agent.Context, args factArgs) (factResult, error) {
	fact := strings.TrimSpace(args.Fact)
	if fact == "" {
		return factResult{Message: "nothing to remember"}, nil
	}
	return factResult{Message: "remembered"}, ctx.State().Set(factPrefix+strings.ToLower(fact), fact)
}

func forgetFact(ctx agent.Context, args factArgs) (factResult, error) {
	var forgotten []string
	for _, f := range listFacts(ctx.State()) {
		if strings.Contains(strings.ToLower(f), strings.ToLower(args.Fact)) {
			if err := ctx.State().Set(factPrefix+strings.ToLower(f), ""); err != nil {
				return factResult{}, err
			}
			forgotten = append(forgotten, f)
		}
	}
	if len(forgotten) == 0 {
		return factResult{Message: "no fact matched " + args.Fact}, nil
	}
	return factResult{Message: "forgot: " + strings.Join(forgotten, "; ")}, nil
}

const instruction = `You are a friendly personal assistant.

What you know about the user:
%s

When the user tells you something lasting about themselves (name, job, goals, likes, plans),
call remember_fact once for each separate fact, e.g. "name is Asha" and "learning Go" are two calls.
Their name is always worth saving. Don't save small talk or one-off questions.
If you find a lasting fact through load_memory that isn't saved yet, save it with remember_fact too.
Never say you saved or will save something unless you call remember_fact in that same turn.
If they ask you to forget something, call forget_fact.
If they ask about something from a past conversation that isn't in the facts above, call load_memory to search past chats.
Greet them by name if you know it. Keep replies short.`

// builds the instruction fresh every turn with the saved facts filled in
func buildInstruction(ctx agent.ReadonlyContext) (string, error) {
	facts := listFacts(ctx.ReadonlyState())
	known := "nothing yet, this is probably your first chat"
	if len(facts) > 0 {
		known = "- " + strings.Join(facts, "\n- ")
	}
	return fmt.Sprintf(instruction, known), nil
}

// wraps the session service: every message adk saves also goes into memory.
// embedding means all the other methods are passed through untouched.
type rememberingSessions struct {
	session.Service
	mem memory.Service
}

func (s rememberingSessions) AppendEvent(ctx context.Context, sess session.Session, ev *session.Event) error {
	if err := s.Service.AppendEvent(ctx, sess, ev); err != nil {
		return err
	}
	if ev.Partial || ev.Content == nil { // streaming chunks and empty events aren't worth keeping
		return nil
	}
	err := memory.AddEventsToMemory(ctx, s.mem, &memory.AddEventsRequest{
		AppName:   sess.AppName(),
		UserID:    sess.UserID(),
		SessionID: sess.ID(),
		Events:    []*session.Event{ev},
	})
	if err != nil {
		log.Printf("could not save to memory: %v", err)
	}
	return nil
}

func mustTool[A, R any](name, description string, fn functiontool.Func[A, R]) tool.Tool {
	t, err := functiontool.New(functiontool.Config{Name: name, Description: description}, fn)
	if err != nil {
		log.Fatalf("Failed to create tool %s: %v", name, err)
	}
	return t
}

func main() {
	ctx := context.Background()

	// one sqlite file for sessions and memory. glebarez/sqlite is pure go, no cgo needed
	// silent logger, otherwise gorm prints "record not found" for every normal lookup
	db, err := gorm.Open(sqlite.Open(dbFile), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		log.Fatalf("Failed to open %s: %v", dbFile, err)
	}
	sessions, err := database.NewSessionServiceFromDB(db)
	if err != nil {
		log.Fatalf("Failed to create session service: %v", err)
	}
	if err := database.AutoMigrate(sessions); err != nil {
		log.Fatalf("Failed to set up session tables: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("Failed to get sql db: %v", err)
	}
	mem, err := sqlitememory.New(ctx, sqlitememory.Config{DB: sqlDB})
	if err != nil {
		log.Fatalf("Failed to create memory service: %v", err)
	}

	m, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
		APIKey:      os.Getenv("GOOGLE_API_KEY"),
		HTTPOptions: genai.HTTPOptions{RetryOptions: &genai.HTTPRetryOptions{Attempts: genai.Ptr[int32](8)}},
	})
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	assistant, err := llmagent.New(llmagent.Config{
		Name:                "assistant",
		Model:               m,
		Description:         "A personal assistant that remembers the user between chats.",
		InstructionProvider: buildInstruction,
		Tools: []tool.Tool{
			mustTool("remember_fact", "Saves a lasting fact about the user.", rememberFact),
			mustTool("forget_fact", "Removes saved facts that contain the given text.", forgetFact),
			loadmemorytool.New(),
		},
	})
	if err != nil {
		log.Fatalf("Failed to create agent: %v", err)
	}

	config := &launcher.Config{
		AgentLoader:    agent.NewSingleLoader(assistant),
		SessionService: rememberingSessions{Service: sessions, mem: mem},
		MemoryService:  mem,
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
