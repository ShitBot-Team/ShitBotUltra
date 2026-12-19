package bootstrap

import (
	"context"
	"slices"

	"github.com/ShitBot-Team/ShitBotUltra/internal/command"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

type CommandSimulationRequest struct {
	CommandName string         `json:"command_name"`
	NodeID      string         `json:"node_id,omitempty"`
	RouteID     string         `json:"route_id,omitempty"`
	Args        []string       `json:"args"`
	Actor       *adapter.Actor `json:"actor,omitempty"`
	PlayerName  string         `json:"player_name,omitempty"`
}

type CommandSimulationResult struct {
	Allowed         bool     `json:"allowed"`
	GroupID         string   `json:"group_id"`
	NodeID          string   `json:"node_id"`
	CommandName     string   `json:"command_name"`
	RenderedCommand string   `json:"rendered_command,omitempty"`
	NodeConnected   bool     `json:"node_connected"`
	CapabilityReady bool     `json:"capability_ready"`
	InCooldown      bool     `json:"in_cooldown"`
	ResolvedPlayer  string   `json:"resolved_player,omitempty"`
	Checks          []string `json:"checks"`
	ErrorCode       string   `json:"error_code,omitempty"`
	ErrorMessage    string   `json:"error_message,omitempty"`
}

type CommandDiagnostic struct {
	Name            string   `json:"name"`
	GroupID         string   `json:"group_id"`
	NodeID          string   `json:"node_id"`
	RouteIDs        []string `json:"route_ids"`
	RequireBinding  bool     `json:"require_binding"`
	CooldownSeconds int      `json:"cooldown_seconds"`
	NodeConnected   bool     `json:"node_connected"`
	AllowExecute    bool     `json:"allow_execute"`
	CapabilityReady bool     `json:"capability_ready"`
	Ready           bool     `json:"ready"`
	Issues          []string `json:"issues"`
}

func (e *Engine) SimulateCommand(ctx context.Context, groupID string, req CommandSimulationRequest) (CommandSimulationResult, error) {
	cfg := e.CurrentConfig()
	if _, ok := cfg.Group(groupID); !ok {
		return CommandSimulationResult{}, fault.New("NOT_FOUND", "服务器群组不存在")
	}
	var matched *config.Command
	for i := range cfg.Commands {
		c := &cfg.Commands[i]
		n, ok := cfg.Node(c.NodeID)
		if !ok || n.NetworkID != groupID {
			continue
		}
		if c.Name != req.CommandName {
			continue
		}
		if req.NodeID != "" && c.NodeID != req.NodeID {
			continue
		}
		matched = c
		break
	}
	if matched == nil {
		return CommandSimulationResult{}, fault.New("NOT_FOUND", "该服务器群组未配置此自定义命令")
	}
	res := CommandSimulationResult{
		GroupID:     groupID,
		NodeID:      matched.NodeID,
		CommandName: matched.Name,
		Checks:      []string{},
	}
	if req.RouteID != "" && len(matched.RouteIDs) > 0 && !slices.Contains(matched.RouteIDs, req.RouteID) {
		res.ErrorCode = "FORBIDDEN"
		res.ErrorMessage = "此命令未授权在所选路由中触发"
		res.Checks = append(res.Checks, "route_scope:failed")
		return res, nil
	}
	res.Checks = append(res.Checks, "route_scope:ok")

	for _, st := range e.Hub.Status() {
		if st.ID == matched.NodeID {
			res.NodeConnected = st.Connected
			res.CapabilityReady = st.Connected && slices.Contains(st.Capabilities, "command.execute")
			break
		}
	}

	actor := adapter.Actor{
		Identity: adapter.Identity{Platform: "admin", Scope: "simulate", ID: "webui"},
		Roles:    []string{"owner"},
	}
	if req.Actor != nil {
		actor = *req.Actor
		if actor.Platform == "" {
			actor.Platform = "admin"
		}
		if actor.Scope == "" {
			actor.Scope = "simulate"
		}
		if actor.ID == "" {
			actor.ID = "webui"
		}
	}

	playerName := req.PlayerName
	if matched.RequireBinding && playerName == "" && req.Actor != nil {
		records, err := e.Bindings.List(ctx, groupID, &actor.Identity, 2, 0)
		if err != nil {
			return CommandSimulationResult{}, err
		}
		if len(records) == 1 {
			playerName = records[0].Player.Name
		}
	}
	res.ResolvedPlayer = playerName

	if err := e.commands.CheckCooldown(*matched, actor); err != nil {
		res.InCooldown = true
		res.Checks = append(res.Checks, "cooldown:active")
	} else {
		res.Checks = append(res.Checks, "cooldown:ready")
	}

	rendered, err := e.commands.Evaluate(*matched, actor, playerName, req.Args)
	if err != nil {
		pub := fault.Public(err)
		res.ErrorCode = pub.Code
		res.ErrorMessage = pub.Message
		res.Checks = append(res.Checks, "evaluate:failed")
		return res, nil
	}
	res.Allowed = true
	res.RenderedCommand = rendered
	res.Checks = append(res.Checks, "evaluate:ok")
	return res, nil
}

func (e *Engine) DiagnoseGroupCommands(groupID string) ([]CommandDiagnostic, error) {
	cfg := e.CurrentConfig()
	if _, ok := cfg.Group(groupID); !ok {
		return nil, fault.New("NOT_FOUND", "服务器群组不存在")
	}
	statusByNode := map[string]struct {
		connected bool
		capReady  bool
	}{}
	for _, st := range e.Hub.Status() {
		statusByNode[st.ID] = struct {
			connected bool
			capReady  bool
		}{
			connected: st.Connected,
			capReady:  st.Connected && slices.Contains(st.Capabilities, "command.execute"),
		}
	}
	groupRoutes := []string{}
	for _, r := range cfg.Routes {
		if len(r.NodeIDs) == 0 || !r.Commands {
			continue
		}
		n, ok := cfg.Node(r.NodeIDs[0])
		if ok && n.NetworkID == groupID {
			groupRoutes = append(groupRoutes, r.ID)
		}
	}

	items := []CommandDiagnostic{}
	for _, c := range cfg.Commands {
		n, ok := cfg.Node(c.NodeID)
		if !ok || n.NetworkID != groupID {
			continue
		}
		allowExec := slices.Contains(n.Actions, "command.execute")
		st := statusByNode[n.ID]
		issues := []string{}
		if !allowExec {
			issues = append(issues, "目标节点未勾选 command.execute 动作权限")
		}
		if !st.connected {
			issues = append(issues, "目标节点当前未连接到 Core")
		} else if !st.capReady {
			issues = append(issues, "在线节点未声明 command.execute 能力")
		}
		if len(groupRoutes) == 0 {
			issues = append(issues, "当前群组尚无开启命令触发的消息路由")
		} else if len(c.RouteIDs) > 0 {
			matchedAny := false
			for _, rid := range c.RouteIDs {
				if slices.Contains(groupRoutes, rid) {
					matchedAny = true
					break
				}
			}
			if !matchedAny {
				issues = append(issues, "绑定的 route_ids 中没有启用命令功能的群组路由")
			}
		}
		if err := command.ValidateTemplateSyntax(c); err != nil {
			issues = append(issues, err.Error())
		}
		items = append(items, CommandDiagnostic{
			Name:            c.Name,
			GroupID:         groupID,
			NodeID:          c.NodeID,
			RouteIDs:        append([]string{}, c.RouteIDs...),
			RequireBinding:  c.RequireBinding,
			CooldownSeconds: c.CooldownSeconds,
			NodeConnected:   st.connected,
			AllowExecute:    allowExec,
			CapabilityReady: st.capReady,
			Ready:           len(issues) == 0,
			Issues:          issues,
		})
	}
	return items, nil
}
