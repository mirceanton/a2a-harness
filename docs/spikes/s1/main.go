// Spike S1: resolve an A2A agent card and do a streaming round trip with a2a-go v2.
// Throwaway. Usage:
//
//	A2A_TOKEN=<jwt> go run . -base https://a2a-gw.home.mirceanton.com/spike-s1/agents/ai-agents/cluster-doctor \
//	   -prompt "Say hello in one short sentence. Do not call any tools." [-second "..."] [-extras]
//
// -base is the agent's URL: the card is read from <base>/.well-known/agent-card.json and
// the JSON-RPC endpoint is <base> itself (the card's own URL is cluster-internal and is
// overridden, which is exactly what the harness backend must do too).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2aclient/agentcard"
)

type bearer struct{ next http.RoundTripper }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if t := os.Getenv("A2A_TOKEN"); t != "" {
		r.Header.Set("Authorization", "Bearer "+t)
	}
	return b.next.RoundTrip(r)
}

var t0 = time.Now()

func ts() string { return fmt.Sprintf("+%6.2fs", time.Since(t0).Seconds()) }

func describe(ev a2a.Event) string {
	switch e := ev.(type) {
	case *a2a.Task:
		return fmt.Sprintf("Task id=%s ctx=%s state=%s artifacts=%d history=%d", e.ID, e.ContextID, e.Status.State, len(e.Artifacts), len(e.History))
	case *a2a.TaskStatusUpdateEvent:
		txt := ""
		if e.Status.Message != nil {
			txt = " msg=" + textOf(e.Status.Message.Parts)
		}
		return fmt.Sprintf("StatusUpdate task=%s ctx=%s state=%s%s", e.TaskID, e.ContextID, e.Status.State, trunc(txt))
	case *a2a.TaskArtifactUpdateEvent:
		return fmt.Sprintf("ArtifactUpdate task=%s artifact=%s append=%v last=%v text=%s", e.TaskID, e.Artifact.ID, e.Append, e.LastChunk, trunc(textOf(e.Artifact.Parts)))
	case *a2a.Message:
		return fmt.Sprintf("Message role=%s ctx=%s task=%s text=%s", e.Role, e.ContextID, e.TaskID, trunc(textOf(e.Parts)))
	}
	return fmt.Sprintf("%T", ev)
}

func trunc(s string) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) > 160 {
		return s[:160] + "..."
	}
	return s
}

func textOf(parts a2a.ContentParts) string {
	var sb strings.Builder
	for _, p := range parts {
		if p != nil && p.Text() != "" {
			sb.WriteString(p.Text())
		} else if p != nil {
			b, _ := json.Marshal(p.Content)
			sb.WriteString(string(b))
		}
	}
	return sb.String()
}

func main() {
	base := flag.String("base", "", "agent base URL (required)")
	prompt := flag.String("prompt", "Say hello in one short sentence. Do not call any tools.", "first prompt")
	second := flag.String("second", "", "optional second prompt, sent with the contextId of the first")
	extras := flag.Bool("extras", false, "also try GetTask, SubscribeToTask, push-config calls on the first task")
	flag.Parse()
	if *base == "" {
		fmt.Fprintln(os.Stderr, "-base is required")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	hc := &http.Client{Transport: bearer{http.DefaultTransport}}

	// 1. agent card (default path /.well-known/agent-card.json)
	card, err := agentcard.NewResolver(hc).Resolve(ctx, strings.TrimSuffix(*base, "/")+"/.well-known/agent-card.json") // v2 resolver: a URL with a path is used verbatim
	if err != nil {
		fmt.Println("RESOLVE FAILED:", err)
		os.Exit(1)
	}
	cj, _ := json.Marshal(card)
	fmt.Printf("%s card: name=%q streaming=%v push=%v\n%s card json: %s\n", ts(), card.Name, card.Capabilities.Streaming, card.Capabilities.PushNotifications, ts(), cj)

	// 2. client: JSON-RPC against <base> (override the card's internal URL)
	iface := a2a.NewAgentInterface(*base, a2a.TransportProtocolJSONRPC)
	iface.ProtocolVersion = "1.0"
	client, err := a2aclient.NewFromEndpoints(ctx, []*a2a.AgentInterface{iface}, a2aclient.WithJSONRPCTransport(hc))
	if err != nil {
		fmt.Println("CLIENT FAILED:", err)
		os.Exit(1)
	}

	send := func(text, contextID string) (taskID a2a.TaskID, ctxID string) {
		msg := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))
		msg.ContextID = contextID
		fmt.Printf("%s --> message/stream (contextId=%q): %s\n", ts(), contextID, text)
		n := 0
		for ev, err := range client.SendStreamingMessage(ctx, &a2a.SendMessageRequest{Message: msg}) {
			if err != nil {
				fmt.Printf("%s STREAM ERROR: %v\n", ts(), err)
				return
			}
			n++
			fmt.Printf("%s <-- #%d %s\n", ts(), n, describe(ev))
			switch e := ev.(type) {
			case *a2a.Task:
				taskID, ctxID = e.ID, e.ContextID
			case *a2a.TaskStatusUpdateEvent:
				taskID, ctxID = e.TaskID, e.ContextID
			case *a2a.TaskArtifactUpdateEvent:
				taskID, ctxID = e.TaskID, e.ContextID
			case *a2a.Message:
				ctxID = e.ContextID
			}
		}
		return
	}

	tid, cid := send(*prompt, "")
	if *second != "" && cid != "" {
		tid2, cid2 := send(*second, cid)
		fmt.Printf("%s second turn: task=%s ctx=%s (same ctx: %v, same task: %v)\n", ts(), tid2, cid2, cid2 == cid, tid2 == tid)
	}

	if *extras && tid != "" {
		task, err := client.GetTask(ctx, &a2a.GetTaskRequest{ID: tid})
		fmt.Printf("%s GetTask: err=%v", ts(), err)
		if task != nil {
			fmt.Printf(" state=%s history=%d artifacts=%d", task.Status.State, len(task.History), len(task.Artifacts))
		}
		fmt.Println()
		fmt.Printf("%s SubscribeToTask (completed task):\n", ts())
		for ev, err := range client.SubscribeToTask(ctx, &a2a.SubscribeToTaskRequest{ID: tid}) {
			if err != nil {
				fmt.Printf("%s   err: %v\n", ts(), err)
				break
			}
			fmt.Printf("%s   %s\n", ts(), describe(ev))
		}
		cfgs, err := client.ListTaskPushConfigs(ctx, &a2a.ListTaskPushConfigRequest{TaskID: tid})
		fmt.Printf("%s ListTaskPushConfigs: n=%d err=%v\n", ts(), len(cfgs), err)
		lt, err := client.ListTasks(ctx, &a2a.ListTasksRequest{})
		if lt != nil {
			fmt.Printf("%s ListTasks: n=%d err=%v\n", ts(), len(lt.Tasks), err)
		} else {
			fmt.Printf("%s ListTasks: err=%v\n", ts(), err)
		}
	}
}
