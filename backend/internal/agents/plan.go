package agents

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"connectrpc.com/connect/v2"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/gitops/render"
)

// planError is a refusal the caller can act on; it carries the Connect code.
type planError struct {
	code connect.Code
	msg  string
}

func (e *planError) Error() string { return e.msg }

func refuse(code connect.Code, format string, args ...any) error {
	return &planError{code: code, msg: fmt.Sprintf(format, args...)}
}

// plan is a change turned into file operations, before any validation or write.
type plan struct {
	kind    string // agent | team
	dir     string // agents | teams
	name    string
	op      harnessv1.ChangeOperation
	writes  map[string][]byte // path -> content, includes the aggregator when it changes
	deletes []string
	// existing is the definition being edited or deleted.
	existing *definition
}

func kindName(k harnessv1.AgentKind) (kind, dir string, err error) {
	switch k {
	case harnessv1.AgentKind_AGENT_KIND_AGENT:
		return "agent", "agents", nil
	case harnessv1.AgentKind_AGENT_KIND_TEAM:
		return "team", "teams", nil
	}
	return "", "", refuse(connect.CodeInvalidArgument, "kind must be agent or team")
}

// serversOf maps the form's tool selections to the renderer's MCP servers.
func serversOf(tools []*harnessv1.ToolSelection) ([]render.MCPServer, error) {
	var out []render.MCPServer
	for _, sel := range tools {
		if len(sel.GetToolNames()) == 0 {
			continue // a server with no tools selected is simply not used
		}
		gated := map[string]bool{}
		for _, n := range sel.GetApprovalToolNames() {
			gated[n] = true
		}
		listed := map[string]bool{}
		s := render.MCPServer{Name: sel.GetServerId()}
		for _, n := range sel.GetToolNames() {
			listed[n] = true
			s.Tools = append(s.Tools, render.Tool{Name: n, RequireApproval: gated[n]})
		}
		for n := range gated {
			if !listed[n] {
				return nil, refuse(connect.CodeInvalidArgument, "approval_tool_names of %q lists %q, which is not in tool_names", sel.GetServerId(), n)
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// selectionsOf is the reverse of serversOf, for GetAgentDefinition.
func selectionsOf(servers []render.MCPServer) []*harnessv1.ToolSelection {
	var out []*harnessv1.ToolSelection
	for _, s := range servers {
		sel := &harnessv1.ToolSelection{ServerId: s.Name}
		for _, t := range s.Tools {
			sel.ToolNames = append(sel.ToolNames, t.Name)
			if t.RequireApproval {
				sel.ApprovalToolNames = append(sel.ApprovalToolNames, t.Name)
			}
		}
		out = append(out, sel)
	}
	return out
}

func definitionProto(d *definition) *harnessv1.AgentDefinition {
	kind := harnessv1.AgentKind_AGENT_KIND_AGENT
	if d.Kind == "team" {
		kind = harnessv1.AgentKind_AGENT_KIND_TEAM
	}
	out := &harnessv1.AgentDefinition{Name: d.Name, Kind: kind, Description: d.Description, IconUrl: d.IconURL, ModelId: d.Model,
		Instructions: d.Instructions, Tools: selectionsOf(d.Servers), MemberNames: d.Members}
	if d.CredentialRef != "" {
		out.CredentialReferences = []string{d.CredentialRef}
	}
	if d.Kind == "team" {
		out.TeamStrategy = harnessv1.TeamStrategy_TEAM_STRATEGY_PARALLEL
	}
	return out
}

// buildPlan turns a change into file operations against the snapshot. It never writes anything.
func (s *Service) buildPlan(sn *snapshot, spec *harnessv1.AgentChangeSpec, clusterHas func(name string) bool) (*plan, error) {
	def := spec.GetDefinition()
	if def == nil {
		return nil, refuse(connect.CodeInvalidArgument, "the change has no definition")
	}
	op := spec.GetOperation()
	if op != harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE && op != harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT && op != harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE {
		return nil, refuse(connect.CodeInvalidArgument, "operation must be create, edit or delete")
	}
	kind, dir, err := kindName(def.GetKind())
	if err != nil {
		return nil, err
	}
	name := def.GetName()
	if err := validateName(name); err != nil {
		return nil, refuse(connect.CodeInvalidArgument, "%v", err)
	}
	p := &plan{kind: kind, dir: dir, name: name, op: op, writes: map[string][]byte{}}
	where := sn.kindDirOf(name)

	switch op {
	case harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE:
		if where != "" || clusterHas(name) {
			return nil, refuse(connect.CodeAlreadyExists, "an agent or team named %q already exists", name)
		}
	default:
		if where == "" {
			return nil, refuse(connect.CodeNotFound, "%q is not in %s", name, s.git.Repo())
		}
		if where != dir {
			return nil, refuse(connect.CodeInvalidArgument, "%q is a %s, not a %s", name, strings.TrimSuffix(where, "s"), kind)
		}
		cur, _, err := sn.readDefinition(name)
		if err != nil {
			return nil, refuse(connect.CodeFailedPrecondition, "cannot read %q from Git: %v", name, err)
		}
		if !cur.Managed {
			return nil, refuse(connect.CodeFailedPrecondition, "%q was not created by the app (its Agent lacks %s=%s), so the app cannot change it safely; edit it in Git", name, labelPartOf, partOfHarness)
		}
		p.existing = cur
	}

	if op == harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE {
		if kind == "agent" {
			for _, t := range s.teamsUsing(sn, name) {
				return nil, refuse(connect.CodeFailedPrecondition, "team %q uses agent %q as a member; remove it from the team first", t, name)
			}
		}
		p.deletes = sn.dirFiles(dir, name)
		p.aggregate(sn, false)
		return p, nil
	}

	var files render.Files
	if kind == "agent" {
		files, err = s.renderAgent(def)
	} else {
		files, err = s.renderTeam(sn, def)
	}
	if err != nil {
		return nil, err
	}
	for rel, content := range files {
		p.writes[path.Join(dir, name, rel)] = content
	}
	if op == harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT {
		for _, old := range sn.dirFiles(dir, name) {
			if _, keep := p.writes[old]; !keep {
				p.deletes = append(p.deletes, old)
			}
		}
	} else {
		p.aggregate(sn, true)
	}
	return p, nil
}

// aggregate adds the aggregator kustomization change to the plan when the list actually changes.
func (p *plan) aggregate(sn *snapshot, add bool) {
	ap := aggregatorPath(p.dir)
	cur := sn.files[ap]
	updated := updateAggregator(cur, p.name, add)
	if string(updated) != string(cur) && updated != nil {
		p.writes[ap] = updated
	}
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// validateName is the renderer's rule: a DNS label of at most 63 characters.
func validateName(name string) error {
	if len(name) == 0 || len(name) > 63 || !dnsLabel.MatchString(name) {
		return fmt.Errorf("name %q must be a DNS label: lowercase letters, digits and '-', 1-63 characters, starting and ending alphanumeric", name)
	}
	return nil
}

func (s *Service) renderAgent(def *harnessv1.AgentDefinition) (render.Files, error) {
	servers, err := serversOf(def.GetTools())
	if err != nil {
		return nil, err
	}
	if len(def.GetCredentialReferences()) > 1 {
		return nil, refuse(connect.CodeInvalidArgument, "an agent takes at most one credential reference")
	}
	in := render.AgentInput{Name: def.GetName(), Description: def.GetDescription(), IconURL: def.GetIconUrl(), Model: def.GetModelId(),
		Instructions: def.GetInstructions(), MCPServers: servers}
	if refs := def.GetCredentialReferences(); len(refs) == 1 {
		in.CredentialRef = refs[0]
	}
	files, err := render.Agent(in, s.renderCfg)
	if err != nil {
		return nil, refuse(connect.CodeInvalidArgument, "%v", err)
	}
	return files, nil
}

func (s *Service) renderTeam(sn *snapshot, def *harnessv1.AgentDefinition) (render.Files, error) {
	style := "parallel"
	if def.GetTeamStrategy() == harnessv1.TeamStrategy_TEAM_STRATEGY_SEQUENTIAL {
		style = "sequential"
	}
	in := render.TeamInput{Name: def.GetName(), Description: def.GetDescription(), IconURL: def.GetIconUrl(), Model: def.GetModelId(),
		Style: style, Instructions: def.GetInstructions()}
	for _, m := range def.GetMemberNames() {
		if sn.kindDirOf(m) != "agents" {
			if sn.kindDirOf(m) == "teams" {
				return nil, refuse(connect.CodeInvalidArgument, "member %q is a team; teams never contain teams", m)
			}
			return nil, refuse(connect.CodeInvalidArgument, "member %q does not exist in %s", m, s.git.Repo())
		}
		md, _, err := sn.readDefinition(m)
		if err != nil {
			return nil, refuse(connect.CodeFailedPrecondition, "cannot read member %q from Git: %v", m, err)
		}
		in.Members = append(in.Members, render.Member{Name: m, Description: md.Description, Instructions: md.Instructions, MCPServers: md.Servers})
	}
	files, err := render.Team(in, s.renderCfg)
	if err != nil {
		return nil, refuse(connect.CodeInvalidArgument, "%v", err)
	}
	return files, nil
}

// teamsUsing lists the teams in Git that name agent as a member.
func (s *Service) teamsUsing(sn *snapshot, agent string) []string {
	var out []string
	seen := map[string]bool{}
	for p := range sn.files {
		parts := strings.Split(p, "/")
		if len(parts) < 3 || parts[0] != "teams" || seen[parts[1]] {
			continue
		}
		seen[parts[1]] = true
		if d, _, err := sn.readDefinition(parts[1]); err == nil {
			for _, m := range d.Members {
				if m == agent {
					out = append(out, parts[1])
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// changed lists the paths the plan writes, sorted, for previews and PR bodies.
func (p *plan) changed() []string {
	out := make([]string, 0, len(p.writes))
	for k := range p.writes {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
