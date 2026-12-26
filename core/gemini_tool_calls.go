package main

import (
	"context"
	"encoding/json"
	"errors"
)

// Bound the work and cache to one exchange. A retried call must receive the
// original response, including a failure whose side effects are unknown.
const maxGeminiCalls = 32

type geminiToolCalls struct {
	seen  map[string]geminiToolReply
	count int
}

type geminiToolReply struct {
	name, args string
	item       map[string]any
}

func (c *geminiToolCalls) response(ctx context.Context, tool voiceToolFunc, id, name string, args map[string]any) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.count++
	if c.count > maxGeminiCalls || len(id) > 256 || len(name) > 128 {
		return nil, errors.New("invalid Gemini tool call")
	}
	// Decoded JSON arguments only. Marshal sorts object keys, so retransmissions
	// with a different wire order are identical even for models without call IDs.
	raw, err := json.Marshal(args)
	if err != nil || len(raw) > 16384 {
		return nil, errors.New("invalid Gemini tool arguments")
	}
	key := "id:" + id
	if id == "" {
		key = "call:" + name + "\x00" + string(raw)
	}
	if v, ok := c.seen[key]; ok {
		if v.name != name || v.args != string(raw) {
			return nil, errors.New("inconsistent Gemini tool call ID")
		}
		return v.item, nil
	}
	if c.seen == nil {
		c.seen = make(map[string]geminiToolReply)
	}
	result := map[string]any{"ok": false, "error": "tools_unavailable"}
	if tool != nil && name != "" {
		res, err := tool(ctx, name, args)
		if err != nil {
			result = map[string]any{"ok": false, "error": "tool_failed"}
		} else if res != nil {
			result = res
		}
	}
	item := map[string]any{"name": name, "response": result}
	if id != "" {
		item["id"] = id
	}
	c.seen[key] = geminiToolReply{name: name, args: string(raw), item: item}
	return item, nil
}
