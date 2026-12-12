package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/command"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/forwarding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	sdkextension "github.com/ShitBot-Team/ShitBotUltra/sdk/extension"
)

func (e *Engine) GameConnected(ctx context.Context, node config.Node, boot string) {
	e.Events.Publish("node.connected", map[string]string{"node_id": node.ID})
	e.Plugins.Emit(sdkextension.Event{Type: "node.connected", NetworkID: node.NetworkID, NodeID: node.ID, Data: json.RawMessage(`{}`)})
}

func (e *Engine) GameDisconnected(ctx context.Context, node config.Node, boot string) {
	_ = e.Players.Disconnect(ctx, node.ID, boot)
	e.Events.Publish("node.disconnected", map[string]string{"node_id": node.ID})
	e.Plugins.Emit(sdkextension.Event{Type: "node.disconnected", NetworkID: node.NetworkID, NodeID: node.ID, Data: json.RawMessage(`{}`)})
}

func (e *Engine) GameHeartbeat(ctx context.Context, node config.Node, boot string) {
	_ = e.Players.Heartbeat(ctx, node.ID, boot)
}

// HandleGame routes an incoming game bridge envelope from a Minecraft node.
func (e *Engine) HandleGame(ctx context.Context, node config.Node, envelope bridge.Envelope) (any, error) {
	if envelope.Kind == "request" {
		return e.handleGameRequest(ctx, node, envelope)
	}
	switch envelope.Type {
	case "player.joined", "player.left", "players.snapshot":
		return nil, e.handlePlayerLifecycleEvent(ctx, node, envelope)
	case "inventory.snapshot":
		var snapshot bridge.InventorySnapshot
		if json.Unmarshal(envelope.Payload, &snapshot) != nil {
			return nil, fault.New("INVALID_INPUT", "背包快照格式无效")
		}
		return nil, e.Inventory.Save(ctx, node, snapshot)
	case "chat.message":
		return nil, e.handleChatEvent(ctx, node, envelope)
	case "server.telemetry":
		var perf bridge.ServerPerformance
		if json.Unmarshal(envelope.Payload, &perf) != nil {
			return nil, fault.New("INVALID_INPUT", "节点遥测数据格式无效")
		}
		if perf.OnlinePlayers < 0 || perf.MaxPlayers < 0 || perf.UsedMemoryBytes < 0 || perf.MaxMemoryBytes < 0 {
			return nil, fault.New("INVALID_INPUT", "节点遥测指标无效")
		}
		e.Hub.UpdateTelemetry(node.ID, perf)
		return nil, nil
	case "server.ready":
		claimed, err := storage.Claim(ctx, e.DB, "ready:"+node.ID, envelope.BootID)
		if err != nil {
			return nil, err
		}
		if claimed {
			e.notify(ctx, node, "服务器 "+node.ServerID+" 已就绪")
		}
		return nil, nil
	default:
		return nil, fault.New("UNSUPPORTED_EVENT", "Core 不支持该事件")
	}
}

func (e *Engine) handleGameRequest(ctx context.Context, node config.Node, envelope bridge.Envelope) (any, error) {
	switch envelope.Type {
	case "login.authorize":
		var request bridge.LoginRequest
		if json.Unmarshal(envelope.Payload, &request) != nil {
			return nil, fault.New("INVALID_INPUT", "登录请求格式无效")
		}
		return e.Bindings.Authorize(ctx, node, request.Player)
	case "binding.get":
		var request struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(envelope.Payload, &request) != nil {
			return nil, fault.New("INVALID_INPUT", "玩家名格式无效")
		}
		record, err := e.Bindings.Find(ctx, node.NetworkID, request.Name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"player": record.Player, "whitelisted": true, "bound": record.Owner != nil}, nil
	default:
		return nil, fault.New("UNSUPPORTED_CAPABILITY", "Core 不支持该请求")
	}
}

func (e *Engine) handlePlayerLifecycleEvent(ctx context.Context, node config.Node, envelope bridge.Envelope) error {
	if err := e.Players.Apply(ctx, node, envelope); err != nil {
		return err
	}
	if envelope.Type != "players.snapshot" {
		claimed, err := storage.Claim(ctx, e.DB, "notification:"+node.ID+":"+envelope.BootID, envelope.MessageID)
		if err != nil {
			return err
		}
		if claimed {
			var event bridge.PlayerEvent
			_ = json.Unmarshal(envelope.Payload, &event)
			verb := "加入了游戏"
			if envelope.Type == "player.left" {
				verb = "离开了游戏"
			}
			e.notify(ctx, node, event.Player.Name+" "+verb)
		}
	}
	e.Events.Publish("players.changed", map[string]string{"network_id": node.NetworkID})
	e.Plugins.Emit(sdkextension.Event{Type: envelope.Type, NetworkID: node.NetworkID, NodeID: node.ID, Data: append(json.RawMessage(nil), envelope.Payload...)})
	return nil
}

func (e *Engine) handleChatEvent(ctx context.Context, node config.Node, envelope bridge.Envelope) error {
	var chat bridge.Chat
	if json.Unmarshal(envelope.Payload, &chat) != nil || len(chat.Text) > 16000 {
		return fault.New("INVALID_INPUT", "聊天事件无效")
	}
	if err := binding.ValidatePlayer(chat.Player); err != nil {
		return err
	}
	if chat.Player.IdentityMode != node.IdentityMode {
		return fault.New("IDENTITY_CONFLICT", "玩家身份模式不一致")
	}
	if chat.OriginID != "" || time.Since(envelope.OccurredAt) > 30*time.Second {
		return nil
	}
	if envelope.OccurredAt.After(time.Now().Add(30 * time.Second)) {
		return fault.New("INVALID_INPUT", "聊天时间超出允许偏差")
	}
	claimed, err := storage.Claim(ctx, e.DB, "chat:"+node.ID+":"+envelope.BootID, envelope.MessageID)
	if err != nil || !claimed {
		return err
	}
	e.forwardGame(ctx, node, chat)
	return nil
}

func (e *Engine) send(ctx context.Context, route config.Route, message adapter.Message) {
	instance := e.Adapters[route.ConnectionID]
	if instance == nil {
		return
	}
	if _, err := instance.Send(ctx, route.Conversation, message); err != nil {
		e.logger.Warn("机器人消息未确认送达", "connection", route.ConnectionID)
		e.Events.Publish("delivery.failed", map[string]string{"connection_id": route.ConnectionID, "error_code": fault.Public(adapterError(err)).Code})
	}
}

func adapterError(err error) error {
	switch {
	case errors.Is(err, adapter.ErrOffline):
		return fault.New("UNAVAILABLE", "机器人连接离线")
	case errors.Is(err, adapter.ErrBusy):
		return fault.New("BUSY", "机器人请求队列已满")
	case errors.Is(err, adapter.ErrUnsupported):
		return fault.New("UNSUPPORTED_CAPABILITY", "机器人不支持该消息或会话操作")
	case errors.Is(err, adapter.ErrUnknownResult):
		return fault.New("RESULT_UNKNOWN", "消息发送结果未知，请确认后再决定是否重发")
	default:
		return err
	}
}

// A reply keeps its originating message ID all the way through rendering or a
// plugin call. Active forwarding and scheduled messages do not acquire a reply
// merely because somebody recently spoke in the same conversation.
func (e *Engine) reply(ctx context.Context, route config.Route, messageID string, message adapter.Message) {
	message.ReplyTo = messageID
	e.send(ctx, route, message)
}

func (e *Engine) notify(ctx context.Context, node config.Node, text string) {
	seen := map[string]bool{}
	for _, r := range e.router.FromGame(node.ID) {
		key := r.ConnectionID + r.Conversation.Key()
		if r.Notifications && !seen[key] {
			seen[key] = true
			e.send(ctx, r, adapter.Text(forwarding.Clean(text, 2000)))
		}
	}
}

func (e *Engine) forwardGame(ctx context.Context, node config.Node, chat bridge.Chat) {
	seen := map[string]bool{}
	for _, r := range e.router.FromGame(node.ID) {
		key := r.ConnectionID + r.Conversation.Key()
		if r.ToBot && !seen[key] {
			seen[key] = true
			e.send(ctx, r, adapter.Text(forwarding.Clean(r.GamePrefix+"["+node.ServerID+"] "+chat.Player.Name+": "+chat.Text, 3000)))
		}
	}
}

func (e *Engine) handleBot(ctx context.Context, event adapter.Event) {
	routes := e.router.FromBot(event)
	if len(routes) == 0 {
		return
	}
	if event.OccurredAt.IsZero() || time.Since(event.OccurredAt) > 2*time.Minute || event.OccurredAt.After(time.Now().Add(30*time.Second)) {
		return
	}
	claimed, err := storage.Claim(ctx, e.DB, "bot:"+event.ConnectionID+":"+event.Conversation.Key(), event.ID)
	if err != nil || !claimed {
		return
	}
	switch event.Type {
	case "member.left":
		e.memberLeft(ctx, event, routes)
		return
	case "member.joined":
		for _, route := range routes {
			if route.Notifications {
				e.send(ctx, route, adapter.Text("欢迎 "+forwarding.Clean(event.Sender.DisplayName, 64)+"，发送 /help 查看绑定指令。"))
				return
			}
		}
		return
	case "message":
	default:
		return
	}
	for _, route := range routes {
		node, _ := e.Config.Node(route.NodeIDs[0])
		data, _ := json.Marshal(event)
		e.Plugins.Emit(sdkextension.Event{Type: "message", NetworkID: node.NetworkID, RouteID: route.ID, Data: data})
	}
	text := strings.TrimSpace(event.Message.PlainText())
	if cmdRoute, stripped, ok := matchCommandRoute(routes, text); ok {
		e.botCommand(ctx, event, cmdRoute, stripped)
		return
	}
	if strings.HasPrefix(text, "/") {
		return
	}
	e.broadcastBotChat(ctx, event, routes)
}

func matchCommandRoute(routes []config.Route, text string) (config.Route, string, bool) {
	// Check explicit non-empty command prefixes (longest match first) before generic '/'.
	bestLen := -1
	var bestRoute config.Route
	bestCmd := ""
	for _, route := range routes {
		if !route.Commands {
			continue
		}
		prefix := strings.TrimSpace(route.CommandPrefix)
		if prefix == "" {
			continue
		}
		if strings.HasPrefix(text, prefix) {
			rest := strings.TrimSpace(strings.TrimPrefix(text, prefix))
			if rest != "" && (len(text) == len(prefix) || text[len(prefix)] == ' ' || strings.HasPrefix(rest, "/")) {
				if !strings.HasPrefix(rest, "/") {
					rest = "/" + rest
				}
				if len(prefix) > bestLen {
					bestLen = len(prefix)
					bestRoute = route
					bestCmd = rest
				}
			}
		}
	}
	if bestLen >= 0 {
		return bestRoute, bestCmd, true
	}
	if strings.HasPrefix(text, "/") {
		for _, route := range routes {
			if route.Commands && strings.TrimSpace(route.CommandPrefix) == "" {
				return route, text, true
			}
		}
	}
	return config.Route{}, "", false
}

func (e *Engine) broadcastBotChat(ctx context.Context, event adapter.Event, routes []config.Route) {
	seen := map[string]bool{}
	for _, route := range routes {
		if !route.ToGame {
			continue
		}
		for _, nodeID := range route.NodeIDs {
			if seen[nodeID] {
				continue
			}
			seen[nodeID] = true
			payload := bridge.Broadcast{
				Text:     forwarding.Clean(route.BotPrefix+event.Sender.DisplayName+": "+forwarding.Text(event.Message), 3000),
				OriginID: event.ConnectionID + ":" + event.ID,
			}
			if _, err := e.Hub.Request(ctx, nodeID, "chat.send", payload); err != nil {
				e.Events.Publish("delivery.failed", map[string]string{"node_id": nodeID})
			}
		}
	}
}

func (e *Engine) botCommand(ctx context.Context, event adapter.Event, route config.Route, text string) {
	ctx = context.WithValue(ctx, botReplyContextKey{}, botReplyContext{routeID: route.ID, messageID: event.ReplyID()})
	reply := func(text string) { e.reply(ctx, route, event.ReplyID(), adapter.Text(text)) }
	args, err := command.Split(strings.TrimPrefix(text, "/"))
	if err != nil || len(args) == 0 {
		reply("命令格式无效；包含空格的玩家名请用双引号包围。")
		return
	}
	node, _ := e.Config.Node(route.NodeIDs[0])
	network := node.NetworkID
	fail := func(err error) { reply(fault.Public(err).Message) }
	if e.imageCommand(ctx, event, route, network, args) {
		return
	}
	switch args[0] {
	case "help":
		reply("/bind \"玩家名\" 验证码\n/unbind \"玩家名\"\n/bindings\n/online\n/profile [\"玩家名\"]\n/inventory [\"玩家名\"]\n/tps（Minecraft 服务器 TPS）")
	case "bind":
		if len(args) != 3 {
			reply("用法：/bind \"玩家名\" 验证码")
			return
		}
		record, err := e.Bindings.Redeem(ctx, network, args[1], args[2], event.Sender.Identity)
		if err != nil {
			fail(err)
			return
		}
		reply("已绑定 " + record.Player.Name + "，现在可以重新进入游戏。")
		e.Events.Publish("bindings.changed", map[string]string{"network_id": network})
	case "unbind":
		if len(args) != 2 {
			reply("用法：/unbind \"玩家名\"")
			return
		}
		record, err := e.Bindings.Remove(ctx, network, args[1], &event.Sender.Identity)
		if err != nil {
			fail(err)
			return
		}
		e.AfterUnbind(ctx, record)
		reply("已解绑 " + record.Player.Name)
	case "bindings":
		records, err := e.Bindings.List(ctx, network, &event.Sender.Identity, 100, 0)
		if err != nil {
			fail(err)
			return
		}
		names := make([]string, 0, len(records))
		for _, record := range records {
			names = append(names, record.Player.Name)
		}
		if len(names) == 0 {
			reply("尚未绑定玩家")
		} else {
			reply("已绑定：" + strings.Join(names, "、"))
		}
	case "online":
		players, err := e.Players.List(ctx, network, true, 1000, 0)
		if err != nil {
			fail(err)
			return
		}
		names := make([]string, 0, len(players))
		for _, p := range players {
			names = append(names, p.Player.Name)
		}
		if e.sendImage(ctx, route, event.ReplyID(), e.Config.Rendering.OnlineTemplate, map[string]any{"network_id": network, "players": players, "updated_at": time.Now().UTC()}) {
			return
		}
		reply(forwarding.Clean(fmt.Sprintf("在线玩家 %d：%s", len(names), strings.Join(names, "、")), 3000))
	default:
		if e.executeCustomCommand(ctx, event, route, network, args, reply, fail) {
			return
		}
		if !e.pluginCommand(ctx, event, route, network, args) {
			reply("未知命令，发送 /help 查看指令。")
		}
	}
}

func (e *Engine) executeCustomCommand(ctx context.Context, event adapter.Event, route config.Route, network string, args []string, reply func(string), fail func(error)) bool {
	for _, c := range e.Config.Commands {
		if c.Name != args[0] || !slices.Contains(route.NodeIDs, c.NodeID) {
			continue
		}
		if len(c.RouteIDs) > 0 && !slices.Contains(c.RouteIDs, route.ID) {
			continue
		}
		playerName := ""
		if c.RequireBinding {
			records, err := e.Bindings.List(ctx, network, &event.Sender.Identity, 2, 0)
			if err != nil {
				fail(err)
				return true
			}
			if len(records) != 1 {
				reply("此快捷命令要求当前账号恰好绑定一个玩家。")
				return true
			}
			playerName = records[0].Player.Name
		}
		line, err := e.commands.Prepare(c, event.Sender, playerName, args[1:])
		if err != nil {
			fail(err)
			return true
		}
		if _, err = e.Hub.Request(ctx, c.NodeID, "command.execute", bridge.Command{Command: line, ActorID: event.Sender.Key()}); err != nil {
			fail(err)
			return true
		}
		reply("游戏节点已确认执行。")
		return true
	}
	return false
}

func (e *Engine) AfterUnbind(ctx context.Context, record binding.Record) {
	e.Events.Publish("bindings.changed", map[string]string{"network_id": record.NetworkID})
	if !e.Config.BindingFor(record.NetworkID).KickOnUnbind {
		return
	}
	for _, node := range e.Config.Nodes {
		if node.NetworkID == record.NetworkID && slices.Contains(node.Actions, "player.kick") {
			if _, err := e.Hub.Request(ctx, node.ID, "player.kick", bridge.Kick{Player: record.Player, Reason: "白名单或绑定已撤销"}); err != nil {
				e.Events.Publish("kick.unconfirmed", map[string]string{"node_id": node.ID})
			}
		}
	}
}

func (e *Engine) memberLeft(ctx context.Context, event adapter.Event, routes []config.Route) {
	seen := map[string]bool{}
	for _, route := range routes {
		if !route.UnbindOnLeave {
			continue
		}
		node, _ := e.Config.Node(route.NodeIDs[0])
		if seen[node.NetworkID] {
			continue
		}
		seen[node.NetworkID] = true
		records, err := e.Bindings.List(ctx, node.NetworkID, &event.Sender.Identity, 1000, 0)
		if err != nil {
			continue
		}
		for _, record := range records {
			removed, err := e.Bindings.Remove(ctx, node.NetworkID, record.Player.Name, &event.Sender.Identity)
			if err == nil {
				e.AfterUnbind(ctx, removed)
			}
		}
	}
}
