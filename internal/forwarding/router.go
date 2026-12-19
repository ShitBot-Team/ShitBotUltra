package forwarding

import (
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

type Router struct {
	mu     sync.RWMutex
	routes []config.Route
}

func cloneRoutes(routes []config.Route) []config.Route {
	out := make([]config.Route, len(routes))
	for i, route := range routes {
		cp := route
		cp.NodeIDs = append([]string{}, route.NodeIDs...)
		out[i] = cp
	}
	return out
}

func New(routes []config.Route) *Router { return &Router{routes: cloneRoutes(routes)} }

// Replace atomically swaps the active forwarding routes.
func (r *Router) Replace(routes []config.Route) {
	cloned := cloneRoutes(routes)
	r.mu.Lock()
	r.routes = cloned
	r.mu.Unlock()
}

func (r *Router) FromBot(e adapter.Event) []config.Route {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := []config.Route{}
	for _, route := range r.routes {
		if route.ConnectionID == e.ConnectionID && route.Conversation == e.Conversation {
			cp := route
			cp.NodeIDs = append([]string{}, route.NodeIDs...)
			result = append(result, cp)
		}
	}
	return result
}
func (r *Router) FromGame(nodeID string) []config.Route {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := []config.Route{}
	for _, route := range r.routes {
		if slices.Contains(route.NodeIDs, nodeID) {
			cp := route
			cp.NodeIDs = append([]string{}, route.NodeIDs...)
			result = append(result, cp)
		}
	}
	return result
}

func Clean(text string, maxRunes int) string {
	var b strings.Builder
	count := 0
	skipFormat := false
	for _, r := range text {
		if skipFormat {
			skipFormat = false
			continue
		}
		if r == '§' {
			skipFormat = true
			continue
		}
		if unicode.IsControl(r) {
			if r == '\n' || r == '\t' {
				r = ' '
			} else {
				continue
			}
		}
		if count >= maxRunes {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

func Text(message adapter.Message) string {
	var b strings.Builder
	for _, seg := range message.Segments {
		switch seg.Type {
		case "text":
			b.WriteString(seg.Text)
		case "image":
			b.WriteString("[图片]")
		case "mention":
			b.WriteString("[@用户]")
		case "reply":
		default:
			b.WriteString("[附件]")
		}
	}
	return Clean(b.String(), 2000)
}
