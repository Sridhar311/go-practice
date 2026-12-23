package main

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/mcptoolset"
	"google.golang.org/genai"
)

// tools come from the official MCP filesystem server (node, started with npx),
// not from go code. we only let the agent use the read-only ones.
var readOnly = []string{
	"read_text_file",
	"read_multiple_files",
	"list_directory",
	"directory_tree",
	"search_files",
	"get_file_info",
	"list_allowed_directories",
}

// paths the agent must never read, even though they're inside the folder
var blocked = []string{".env", "/.git/", "expenses.csv", "/notes/"}

func isBlocked(path string) bool {
	path = filepath.ToSlash(path)
	for _, b := range blocked {
		if strings.Contains(path, b) || strings.HasSuffix(path, strings.TrimSuffix(b, "/")) {
			return true
		}
	}
	return false
}

// runs before every tool call. returning a result skips the real tool.
func guard(_ agent.Context, t tool.Tool, args map[string]any) (map[string]any, error) {
	var paths []string
	if p, ok := args["path"].(string); ok {
		paths = append(paths, p)
	}
	if ps, ok := args["paths"].([]any); ok {
		for _, p := range ps {
			if s, ok := p.(string); ok {
				paths = append(paths, s)
			}
		}
	}
	for _, p := range paths {
		if isBlocked(p) {
			log.Printf("guard: blocked %s on %s", t.Name(), p)
			return map[string]any{"error": "access denied: " + p + " is private"}, nil
		}
	}

	// .git is huge and useless here, keep it out of tree listings
	if t.Name() == "directory_tree" {
		args["excludePatterns"] = []any{".git", "notes", ".env", "expenses.csv"}
	}
	return nil, nil
}

func main() {
	ctx := context.Background()

	// folder to explore, defaults to the parent folder (all the practice agents)
	dir := os.Getenv("CODE_DIR")
	if dir == "" {
		dir = ".."
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		log.Fatalf("Bad folder: %v", err)
	}

	m, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
		APIKey:      os.Getenv("GOOGLE_API_KEY"),
		HTTPOptions: genai.HTTPOptions{RetryOptions: &genai.HTTPRetryOptions{}},
	})
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	files, err := mcptoolset.New(mcptoolset.Config{
		Transport: &mcp.CommandTransport{
			Command: exec.Command("npx", "-y", "@modelcontextprotocol/server-filesystem", dir),
		},
		ToolFilter: tool.StringPredicate(readOnly),
	})
	if err != nil {
		log.Fatalf("Failed to start MCP filesystem server: %v", err)
	}

	codeAgent, err := llmagent.New(llmagent.Config{
		Name:        "code_explorer",
		Model:       m,
		Description: "Answers questions about the Go code in a folder.",
		Instruction: `You help the user understand the Go code in ` + dir + `.
Always look at the real files with your tools before answering; never guess what code says.
Start with directory_tree or list_directory if you don't know where something is.
Use full paths under ` + dir + `.
When you explain code, name the file and quote the few lines that matter.
Keep answers short and plain, the user is learning Go.
If a tool says access is denied, reply with a short sentence saying that file is private and can't be shown.`,
		Toolsets:            []tool.Toolset{files},
		BeforeToolCallbacks: []llmagent.BeforeToolCallback{guard},
	})
	if err != nil {
		log.Fatalf("Failed to create agent: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(codeAgent),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
