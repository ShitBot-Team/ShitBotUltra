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
	"github.com/ShitBot-Team/ShitBotUltra/internal/passwordreset"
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
		if !validPerformanceMetrics(perf) {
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
	instance := e.Adapter(route.ConnectionID)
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
	cfg := e.CurrentConfig()
	for _, route := range routes {
		node, _ := cfg.Node(route.NodeIDs[0])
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
	ctx = context.WithValue(ctx, preferredConnectionKey{}, event.ConnectionID)
	reply := func(text string) { e.reply(ctx, route, event.ReplyID(), adapter.Text(text)) }
	cfg := e.CurrentConfig()
	args, err := command.Split(strings.TrimPrefix(text, "/"))
	if err != nil || len(args) == 0 {
		reply("命令格式无效；包含空格的玩家名请用双引号包围。")
		return
	}
	node, _ := cfg.Node(route.NodeIDs[0])
	network := node.NetworkID
	fail := func(err error) { reply(fault.Public(err).Message) }
	if e.imageCommand(ctx, event, route, network, args) {
		return
	}
	switch args[0] {
	case "help":
		reply("/bind \"玩家名\" 验证码\n/unbind \"玩家名\"\n/bindings\n/online\n/profile [\"玩家名\"]\n/inventory [\"玩家名\"]\n/tps（Minecraft 服务器 TPS）\n/resetpassword [\"玩家名\"]（重置游戏登录密码）\n/changepassword [\"玩家名\"] 新密码（修改游戏登录密码）\n/setemail 邮箱（设置密码找回邮箱）")
	case "resetpassword", "重置密码":
		e.handleBotPasswordReset(ctx, event, route, network, args[1:], reply, fail)
	case "changepassword", "改密", "修改密码":
		e.handleBotPasswordChange(ctx, event, route, network, args[1:], reply, fail)
	case "setemail", "绑定邮箱":
		e.handleBotSetEmail(ctx, event, network, args[1:], reply, fail)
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
		if e.sendImage(ctx, route, event.ReplyID(), cfg.Rendering.OnlineTemplate, map[string]any{"network_id": network, "players": players, "updated_at": time.Now().UTC()}) {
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
	for _, c := range e.CurrentConfig().Commands {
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
	cfg := e.CurrentConfig()
	if !cfg.BindingFor(record.NetworkID).KickOnUnbind {
		return
	}
	for _, node := range cfg.Nodes {
		if node.NetworkID == record.NetworkID && slices.Contains(node.Actions, "player.kick") {
			if _, err := e.Hub.Request(ctx, node.ID, "player.kick", bridge.Kick{Player: record.Player, Reason: "白名单或绑定已撤销"}); err != nil {
				e.Events.Publish("kick.unconfirmed", map[string]string{"node_id": node.ID})
			}
		}
	}
}

func (e *Engine) memberLeft(ctx context.Context, event adapter.Event, routes []config.Route) {
	cfg := e.CurrentConfig()
	seen := map[string]bool{}
	for _, route := range routes {
		if !route.UnbindOnLeave {
			continue
		}
		node, _ := cfg.Node(route.NodeIDs[0])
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

func (e *Engine) resolveOwnedPlayerBinding(ctx context.Context, network string, actor adapter.Identity, playerName string) (binding.Record, error) {
	if playerName != "" {
		record, err := e.Bindings.Find(ctx, network, playerName)
		if err != nil {
			return binding.Record{}, err
		}
		if record.Owner == nil || *record.Owner != actor {
			return binding.Record{}, fault.New("FORBIDDEN", "只能操作本人绑定的游戏账号")
		}
		return record, nil
	}
	records, err := e.Bindings.List(ctx, network, &actor, 2, 0)
	if err != nil {
		return binding.Record{}, err
	}
	if len(records) == 0 {
		return binding.Record{}, fault.New("NOT_FOUND", "你尚未在当前服务器群组绑定任何玩家")
	}
	if len(records) > 1 {
		return binding.Record{}, fault.New("INVALID_INPUT", "当前账号绑定了多个玩家，请在指令中指定玩家名")
	}
	return records[0], nil
}

func (e *Engine) handleBotPasswordReset(ctx context.Context, event adapter.Event, route config.Route, network string, args []string, reply func(string), fail func(error)) {
	if len(args) > 1 {
		reply("用法：/resetpassword [\"玩家名\"]")
		return
	}
	if e.PasswordReset == nil {
		reply("密码重置服务尚未就绪。")
		return
	}
	playerName := ""
	if len(args) == 1 {
		playerName = args[0]
	}
	record, err := e.resolveOwnedPlayerBinding(ctx, network, event.Sender.Identity, playerName)
	if err != nil {
		fail(err)
		return
	}
	configuredDelivery := strings.ToLower(strings.TrimSpace(e.CurrentConfig().PasswordReset.DeliveryMode))
	if event.Conversation.Kind != "private" && configuredDelivery == "reply" {
		reply("为防止临时密码在群聊中泄露，请私聊机器人使用 /resetpassword，或将投递方式改为 private_message / email / auto。")
		return
	}
	deliveryMode := ""
	if event.Conversation.Kind == "private" && configuredDelivery == "reply" {
		deliveryMode = "reply"
	}
	outcome, err := e.PasswordReset.ResetPassword(ctx, passwordreset.ResetInput{
		NetworkID:    network,
		Player:       record.Player,
		Actor:        event.Sender.Identity,
		DeliveryMode: deliveryMode,
		Reason:       "bot_reset",
	})
	if err != nil {
		fail(err)
		return
	}
	e.Events.Publish("password.reset", map[string]any{
		"network_id":  network,
		"node_id":     outcome.NodeID,
		"player_name": outcome.PlayerName,
		"delivered":   outcome.DeliveredVia,
	})
	if outcome.GeneratedPassword != "" && event.Conversation.Kind == "private" {
		hint := "请尽快登录游戏修改密码，切勿泄露给他人。"
		if outcome.RequireForceChange {
			hint = "下次登录游戏时将被要求强制修改密码。"
		}
		reply(fmt.Sprintf("已为 %s 重置密码。\n新临时密码：%s\n%s", outcome.PlayerName, outcome.GeneratedPassword, hint))
		return
	}
	viaText := formatDeliveryLabels(outcome.DeliveredVia)
	msg := fmt.Sprintf("已为 %s 重置游戏密码，新临时密码已通过 %s 发送，请查收。", outcome.PlayerName, viaText)
	if outcome.RequireForceChange {
		msg += " 下次登录游戏需先修改密码。"
	}
	if len(outcome.Warnings) > 0 {
		msg += "（提示：" + strings.Join(outcome.Warnings, "；") + "）"
	}
	reply(msg)
}

func (e *Engine) handleBotPasswordChange(ctx context.Context, event adapter.Event, route config.Route, network string, args []string, reply func(string), fail func(error)) {
	var playerName, newPassword string
	switch len(args) {
	case 1:
		newPassword = args[0]
	case 2:
		playerName = args[0]
		newPassword = args[1]
	default:
		reply("用法：/changepassword [\"玩家名\"] 新密码（建议私聊机器人执行）")
		return
	}
	if e.PasswordReset == nil {
		reply("密码修改服务尚未就绪。")
		return
	}
	if event.Conversation.Kind != "private" {
		reply("为防止密码在群聊中泄露，请私聊机器人使用 /changepassword，或使用 /resetpassword 通过邮箱/私信接收临时密码。")
		return
	}
	record, err := e.resolveOwnedPlayerBinding(ctx, network, event.Sender.Identity, playerName)
	if err != nil {
		fail(err)
		return
	}
	outcome, err := e.PasswordReset.ChangePassword(ctx, passwordreset.ChangeInput{
		NetworkID:    network,
		Player:       record.Player,
		Actor:        event.Sender.Identity,
		NewPassword:  newPassword,
		DeliveryMode: "reply",
	})
	if err != nil {
		fail(err)
		return
	}
	e.Events.Publish("password.changed", map[string]any{
		"network_id":  network,
		"node_id":     outcome.NodeID,
		"player_name": outcome.PlayerName,
	})
	reply(fmt.Sprintf("已为 %s 修改游戏密码。如非本人操作请及时联系管理员。", outcome.PlayerName))
}

func (e *Engine) handleBotSetEmail(ctx context.Context, event adapter.Event, network string, args []string, reply func(string), fail func(error)) {
	if len(args) != 1 && len(args) != 2 {
		reply("用法：/setemail [\"玩家名\"] 邮箱地址")
		return
	}
	if e.PasswordReset == nil {
		reply("邮箱配置服务尚未就绪。")
		return
	}
	playerName := ""
	email := args[0]
	if len(args) == 2 {
		playerName = args[0]
		email = args[1]
	}
	record, err := e.resolveOwnedPlayerBinding(ctx, network, event.Sender.Identity, playerName)
	if err != nil {
		fail(err)
		return
	}
	if err := e.PasswordReset.SetEmail(ctx, network, record.Player.Name, email); err != nil {
		fail(err)
		return
	}
	reply(fmt.Sprintf("已为 %s 设置找回邮箱。", record.Player.Name))
}

func formatDeliveryLabels(channels []string) string {
	labels := make([]string, 0, len(channels))
	for _, ch := range channels {
		switch ch {
		case "email":
			labels = append(labels, "邮件")
		case "private_message":
			labels = append(labels, "私信")
		case "reply":
			labels = append(labels, "当前会话")
		case "admin":
			labels = append(labels, "管理端")
		default:
			labels = append(labels, ch)
		}
	}
	if len(labels) == 0 {
		return "默认通道"
	}
	return strings.Join(labels, "、")
}
