package main

import (
	"context"
	"errors"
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
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
)

// one key per item - tool calls run in parallel, a single list key got overwritten
const itemPrefix = "item:"

type item struct {
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

type itemArgs struct {
	Name     string `json:"name" jsonschema:"item name, e.g. milk"`
	Quantity int    `json:"quantity,omitempty" jsonschema:"how many; leave out for 1 when adding, or to remove the item entirely"`
}

type noArgs struct{}

type listResult struct {
	Items   []item `json:"items"`
	Message string `json:"message,omitempty"`
}

// can be float64 if state went through json
func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

func getQty(ctx agent.Context, name string) (int, error) {
	v, err := ctx.State().Get(itemPrefix + name)
	if errors.Is(err, session.ErrStateKeyNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return toInt(v), nil
}

// no delete in State, 0 = removed
func setQty(ctx agent.Context, name string, qty int) error {
	return ctx.State().Set(itemPrefix+name, max(qty, 0))
}

func currentItems(ctx agent.Context) []item {
	list := map[string]int{}
	for key, v := range ctx.State().All() {
		name, ok := strings.CutPrefix(key, itemPrefix)
		if qty := toInt(v); ok && qty > 0 {
			list[name] = qty
		}
	}

	items := make([]item, 0, len(list))
	for _, name := range slices.Sorted(maps.Keys(list)) {
		items = append(items, item{Name: name, Quantity: list[name]})
	}
	return items
}

func normalize(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func addItem(ctx agent.Context, args itemArgs) (listResult, error) {
	name := normalize(args.Name)
	if name == "" {
		return listResult{Message: "item name is empty"}, nil
	}
	qty := args.Quantity
	if qty <= 0 {
		qty = 1
	}

	have, err := getQty(ctx, name)
	if err != nil {
		return listResult{}, err
	}
	if err := setQty(ctx, name, have+qty); err != nil {
		return listResult{}, err
	}
	return listResult{Message: fmt.Sprintf("added %d %s, now %d", qty, name, have+qty)}, nil
}

func removeItem(ctx agent.Context, args itemArgs) (listResult, error) {
	name := normalize(args.Name)
	have, err := getQty(ctx, name)
	if err != nil {
		return listResult{}, err
	}
	if have == 0 {
		return listResult{Message: name + " is not on the list"}, nil
	}

	left := 0
	if args.Quantity > 0 && args.Quantity < have {
		left = have - args.Quantity
	}
	if err := setQty(ctx, name, left); err != nil {
		return listResult{}, err
	}
	if left > 0 {
		return listResult{Message: fmt.Sprintf("removed %d %s, %d left", args.Quantity, name, left)}, nil
	}
	return listResult{Message: "removed " + name}, nil
}

func listItems(ctx agent.Context, _ noArgs) (listResult, error) {
	items := currentItems(ctx)
	if len(items) == 0 {
		return listResult{Items: items, Message: "the list is empty"}, nil
	}
	return listResult{Items: items}, nil
}

func clearList(ctx agent.Context, _ noArgs) (listResult, error) {
	for _, it := range currentItems(ctx) {
		if err := setQty(ctx, it.Name, 0); err != nil {
			return listResult{}, err
		}
	}
	return listResult{Items: []item{}, Message: "list cleared"}, nil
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

	model, err := gemini.NewModel(ctx, "gemini-flash-lite-latest", &genai.ClientConfig{
		APIKey: os.Getenv("GOOGLE_API_KEY"),
	})
	if err != nil {
		log.Fatalf("Failed to create model: %v", err)
	}

	tools := []tool.Tool{
		mustTool("add_item", "Adds an item to the shopping list, or increases its quantity if it's already there.", addItem),
		mustTool("remove_item", "Removes an item from the shopping list, or lowers its quantity if a quantity is given.", removeItem),
		mustTool("list_items", "Returns everything currently on the shopping list.", listItems),
		mustTool("clear_list", "Removes every item from the shopping list.", clearList),
	}

	shoppingAgent, err := llmagent.New(llmagent.Config{
		Name:        "shopping_list_agent",
		Model:       model,
		Description: "Keeps track of a shopping list.",
		Instruction: `You manage the user's shopping list.
Always use the tools to change or read the list; never rely on memory of earlier turns for what is on it.
When the user mentions several items at once, call add_item or remove_item once per item.
Use singular, simple item names ("apple", not "Apples" or "some apples").
Before calling clear_list, ask the user to confirm, and only clear it after they say yes.
Keep replies short. When showing the list, put one item per line with its quantity.`,
		Tools: tools,
	})
	if err != nil {
		log.Fatalf("Failed to create agent: %v", err)
	}

	config := &launcher.Config{
		AgentLoader: agent.NewSingleLoader(shoppingAgent),
	}

	l := full.NewLauncher()
	if err = l.Execute(ctx, config, os.Args[1:]); err != nil {
		log.Fatalf("Run failed: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
