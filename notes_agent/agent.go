package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"regexp"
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

const notesDir = "notes"

// os.Root keeps every file op inside notesDir, even with names like "../x"
var notes *os.Root

type titleArgs struct {
	Title string `json:"title" jsonschema:"note title, e.g. groceries"`
}

type writeArgs struct {
	Title   string `json:"title" jsonschema:"note title, e.g. groceries"`
	Content string `json:"content" jsonschema:"text to write"`
}

type noArgs struct{}

type noteInfo struct {
	Title   string `json:"title"`
	Updated string `json:"updated"`
	Bytes   int64  `json:"bytes"`
}

type result struct {
	Message string     `json:"message,omitempty"`
	Content string     `json:"content,omitempty"`
	Notes   []noteInfo `json:"notes,omitempty"`
}

var unsafeChars = regexp.MustCompile(`[^a-z0-9]+`)

// "My Groceries!" -> "my-groceries.txt"
func fileName(title string) (string, bool) {
	slug := strings.Trim(unsafeChars.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if slug == "" {
		return "", false
	}
	return slug + ".txt", true
}

// one line, one newline - the model sometimes sends "\nbread"
func line(s string) string {
	return strings.Trim(s, "\n") + "\n"
}

func exists(name string) bool {
	_, err := notes.Stat(name)
	return err == nil
}

// only ask before saving if it would overwrite something
func overwrites(args writeArgs) bool {
	name, ok := fileName(args.Title)
	return ok && exists(name)
}

func saveNote(_ agent.Context, args writeArgs) (result, error) {
	name, ok := fileName(args.Title)
	if !ok {
		return result{Message: "title needs at least one letter or number"}, nil
	}
	if err := notes.WriteFile(name, []byte(line(args.Content)), 0o644); err != nil {
		return result{}, err
	}
	return result{Message: "saved " + name}, nil
}

func appendNote(_ agent.Context, args writeArgs) (result, error) {
	name, ok := fileName(args.Title)
	if !ok {
		return result{Message: "title needs at least one letter or number"}, nil
	}
	f, err := notes.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return result{}, err
	}
	defer f.Close()
	if _, err := f.WriteString(line(args.Content)); err != nil {
		return result{}, err
	}
	return result{Message: "added to " + name}, nil
}

func readNote(_ agent.Context, args titleArgs) (result, error) {
	name, ok := fileName(args.Title)
	if !ok {
		return result{Message: "invalid title"}, nil
	}
	data, err := notes.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return result{Message: fmt.Sprintf("no note called %q", args.Title)}, nil
	}
	if err != nil {
		return result{}, err
	}
	return result{Content: string(data)}, nil
}

func listNotes(_ agent.Context, _ noArgs) (result, error) {
	entries, err := fs.ReadDir(notes.FS(), ".")
	if err != nil {
		return result{}, err
	}

	var list []noteInfo
	for _, e := range entries {
		title, ok := strings.CutSuffix(e.Name(), ".txt")
		if !ok || e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		list = append(list, noteInfo{
			Title:   title,
			Updated: info.ModTime().Format("2 Jan 2006 15:04"),
			Bytes:   info.Size(),
		})
	}
	if len(list) == 0 {
		return result{Message: "no notes yet"}, nil
	}
	return result{Notes: list}, nil
}

func deleteNote(ctx agent.Context, args titleArgs) (result, error) {
	name, ok := fileName(args.Title)
	if !ok || !exists(name) {
		return result{Message: fmt.Sprintf("no note called %q", args.Title)}, nil
	}
	if err := notes.Remove(name); err != nil {
		return result{}, err
	}
	return result{Message: "deleted " + name}, nil
}

// don't ask to confirm deleting a note that isn't there
func noteExists(args titleArgs) bool {
	name, ok := fileName(args.Title)
	return ok && exists(name)
}

func mustTool[A, R any](cfg functiontool.Config, fn functiontool.Func[A, R]) tool.Tool {
	t, err := functiontool.New(cfg, fn)
	if err != nil {
		log.Fatalf("Failed to create tool %s: %v", cfg.Name, err)
	}
	return t
}

func main() {
	ctx := context.Background()

	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		log.Fatalf("Failed to create notes dir: %v", err)
	}
	var err error
	notes, err = os.OpenRoot(notesDir)
	if err != nil {
		log.Fatalf("Failed to open notes dir: %v", err)
	}
	defer notes.Close()

	model, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
		APIKey: os.Getenv("GOOGLE_API_KEY"),
	})
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	tools := []tool.Tool{
		mustTool(functiontool.Config{
			Name:                        "save_note",
			Description:                 "Creates a note, or replaces the whole text of an existing one.",
			RequireConfirmationProvider: overwrites,
		}, saveNote),
		mustTool(functiontool.Config{
			Name:        "append_note",
			Description: "Adds text to the end of a note, creating it if needed.",
		}, appendNote),
		mustTool(functiontool.Config{
			Name:        "read_note",
			Description: "Returns the full text of a note.",
		}, readNote),
		mustTool(functiontool.Config{
			Name:        "list_notes",
			Description: "Lists all notes with when they were last changed.",
		}, listNotes),
		mustTool(functiontool.Config{
			Name:                        "delete_note",
			Description:                 "Deletes a note.",
			RequireConfirmationProvider: noteExists,
		}, deleteNote),
	}

	notesAgent, err := llmagent.New(llmagent.Config{
		Name:        "notes_agent",
		Model:       model,
		Description: "Saves, reads and manages text notes on disk.",
		Instruction: `You manage the user's notes, stored as text files.
Use short lowercase titles like "groceries" or "meeting ideas".
To add to an existing note use append_note, not save_note, so nothing is lost.
If you're not sure which note the user means, call list_notes first.
When reading a note back, show its text as-is.
If the user rejects a delete or overwrite, tell them nothing was changed.`,
		Tools: tools,
	})
	if err != nil {
		log.Fatalf("Failed to create agent: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(notesAgent),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
