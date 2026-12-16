export const agents = [
  {
    id: "homelab",
    name: "Homelab Ops",
    kind: "Team",
    icon: "layers",
    tone: "jade",
    description:
      "Investigate infrastructure, trace incidents, and keep the lab healthy.",
    model: "Claude Sonnet 4.6",
    prompt:
      "You are the operator for Mircea’s homelab. Inspect the live state before drawing conclusions. Use metrics and Kubernetes events to establish a timeline, and cite the evidence behind every recommendation.\n\nPrefer read-only investigation. Ask before restarting workloads, editing manifests, or changing any persistent state.",
    tools: [
      {
        server: "prometheus",
        names: ["query_range", "list_alerts", "get_targets"],
      },
      { server: "kubernetes", names: ["list_pods", "get_events", "get_logs"] },
    ],
  },
  {
    id: "media",
    name: "Media Librarian",
    kind: "Agent",
    icon: "film",
    tone: "lavender",
    description:
      "Find, organize, and audit the media in your Jellyfin library.",
    model: "Claude Haiku 4.5",
    prompt:
      "You maintain a tidy Jellyfin library. Report duplicate files, missing subtitles, and incomplete metadata. Ask for approval before reorganizing or removing files.",
    tools: [
      {
        server: "jellyfin",
        names: ["search_library", "get_item", "list_collections"],
      },
      { server: "storage", names: ["stat_file", "list_directory"] },
    ],
  },
  {
    id: "storage",
    name: "Storage Monitor",
    kind: "Agent",
    icon: "database",
    tone: "gold",
    description: "Track capacity, review backups, and spot disk health issues.",
    model: "Claude Sonnet 4.6",
    prompt:
      "Review storage health and backup status. Explain what changed since the last check and suggest the smallest safe next step. Do not modify backup retention or storage configuration without approval.",
    tools: [
      {
        server: "storage",
        names: ["list_pools", "get_smart_status", "list_snapshots"],
      },
    ],
  },
  {
    id: "general",
    name: "General Assistant",
    kind: "Agent",
    icon: "spark",
    tone: "clay",
    description:
      "Think through an idea, draft something, or ask a quick question.",
    model: "Claude Sonnet 4.6",
    prompt:
      "You are a practical, thoughtful assistant. Keep answers direct, state assumptions clearly, and ask questions when the intended outcome is unclear.",
    tools: [],
  },
];

const conversations = [
  [
    "alerts",
    "Prometheus multi-cluster alerts",
    "homelab",
    "Today",
    "Can you check why alerts from the edge cluster are firing?",
    "The edge cluster missed three scrapes after the node reboot. The target is healthy again; I’d watch the scrape error rate before changing any thresholds.",
  ],
  [
    "inventory",
    "Homelab inventory",
    "homelab",
    "Today",
    "Give me an inventory of the homelab.",
    "I found three Kubernetes nodes, two storage pools, and one edge gateway. The spare compute node is currently cordoned.",
  ],
  [
    "handover",
    "YouTube project handover",
    "general",
    "Yesterday",
    "Draft a handover for the video about gaming in containers.",
    "Here’s a handover covering the capture checklist, narration notes, and B-roll still needed.",
  ],
  [
    "backups",
    "Check NAS backups",
    "storage",
    "Yesterday",
    "Did the overnight backup finish?",
    "Yes. The offsite snapshot finished at 03:42 UTC. Its checksum matches, and the next verification run is on Friday.",
  ],
  [
    "media-audit",
    "Jellyfin library audit",
    "media",
    "Dec 12",
    "What’s missing from my media library?",
    "I found two duplicate movies and five episodes without subtitles. I can prepare a cleanup list for review.",
  ],
  [
    "rollout",
    "Review the Flux rollout",
    "homelab",
    "Dec 11",
    "Did the monitoring rollout reconcile?",
    "The monitoring Kustomization is ready. One Grafana dashboard ConfigMap changed, and all workloads are healthy.",
  ],
  [
    "sponsor",
    "Sponsorship reply",
    "general",
    "Dec 10",
    "Help me reply to the AMD sponsorship email.",
    "I’d open with the audience fit, then propose a short call to align on the deliverables and timeline.",
  ],
  [
    "pool",
    "Plan the new storage pool",
    "storage",
    "Dec 9",
    "Compare mirror and RAIDZ for these NAS drives.",
    "For this pool, a mirror gives you easier incremental expansion; RAIDZ yields more usable capacity up front.",
  ],
  [
    "subtitles",
    "Missing subtitles from season two",
    "media",
    "Dec 8",
    "Which episodes are missing English subtitles?",
    "Episodes three and seven are missing English subtitles. The rest of season two has both English and Romanian tracks.",
  ],
  [
    "gateway",
    "Retired edge gateway notes",
    "homelab",
    "Dec 4",
    "Summarize what we changed before retiring the old gateway.",
    "The old gateway stopped serving DNS after the failover. Its configuration was archived for reference.",
    true,
  ],
];

export const initialChats = conversations.map(
  ([id, title, agent, date, question, answer, archived = false]) => ({
    id,
    title,
    agent,
    date,
    archived,
    messages: [
      { role: "user", text: question },
      { role: "agent", text: answer },
    ],
  }),
);

export const initialApprovals = [
  {
    id: "restart",
    title: "Restart the monitoring collector",
    source: "Automation",
    run: "prometheus-0914",
    context: "Prometheus triage · 12 min ago",
    detail:
      "Homelab Ops wants to restart the collector in the monitoring namespace.",
    type: "approval",
  },
  {
    id: "cluster",
    title: "Which cluster should I check?",
    source: "Chat",
    chat: "inventory",
    context: "Homelab inventory · 35 min ago",
    detail: "Homelab Ops needs a cluster name before continuing the inventory.",
    type: "question",
  },
];

export const initialAutomations = [
  {
    id: "prometheus-triage",
    name: "Prometheus triage",
    schedule: "Alertmanager webhook",
    trigger: "webhook",
    prompt:
      "Summarize the incoming alert, check current metrics, and suggest the next step.",
    policy: "approval",
    agent: "homelab",
    status: "Active",
  },
  {
    id: "inventory-refresh",
    name: "Inventory refresh",
    trigger: "schedule",
    cron: "0 8 * * *",
    zone: "UTC",
    prompt:
      "List active workloads and report what changed since the previous inventory.",
    policy: "read-only",
    agent: "homelab",
    status: "Active",
  },
  {
    id: "nas-backup-digest",
    name: "NAS backup digest",
    trigger: "schedule",
    cron: "30 7 * * *",
    zone: "UTC",
    prompt:
      "Check overnight backup results and flag missed jobs or checksum errors.",
    policy: "read-only",
    agent: "storage",
    status: "Active",
  },
  {
    id: "jellyfin-audit",
    name: "Jellyfin media audit",
    trigger: "schedule",
    cron: "0 6 * * 1",
    zone: "UTC",
    prompt:
      "Find duplicate media and missing subtitles. Summarize the findings.",
    policy: "read-only",
    agent: "media",
    status: "Paused",
  },
];

export const initialRuns = [
  {
    id: "prometheus-0914",
    automation: "prometheus-triage",
    agent: "homelab",
    trigger: "Alertmanager webhook",
    date: "Today, 09:14",
    daysAgo: 0,
    state: "Waiting",
    summary:
      "The monitoring collector stopped reporting from the edge cluster. This run is waiting for permission to restart it.",
    transcript: [
      {
        role: "automation",
        text: "Investigate the TargetDown alert for the monitoring collector in the edge cluster. Check current metrics and recommend the next step.",
      },
      {
        role: "tool",
        name: "prometheus.get_targets",
        text: 'Input: cluster="edge", job="collector"\nResult: target down; last three scrapes timed out.',
      },
      {
        role: "tool",
        name: "kubernetes.get_events",
        text: 'Input: namespace="monitoring"\nResult: collector readiness probe failed after the node reboot.',
      },
      {
        role: "agent",
        text: "The collector stopped responding after the edge node rebooted, while the other monitoring targets stayed healthy. I requested approval to restart just the collector. No restart has been issued.",
      },
    ],
    events: [
      [
        "09:14",
        "Alert received",
        "Alertmanager reported a missing collector target in the edge cluster.",
      ],
      [
        "09:14",
        "Metrics checked",
        "Three consecutive scrapes failed. The remaining targets are healthy.",
      ],
      [
        "09:15",
        "Approval requested",
        "Homelab Ops requested permission to restart the collector.",
      ],
    ],
  },
  {
    id: "inventory-0800",
    automation: "inventory-refresh",
    agent: "homelab",
    trigger: "Schedule",
    date: "Today, 08:00",
    daysAgo: 0,
    activeSeconds: 54,
    state: "Succeeded",
    summary:
      "Inventory refreshed. Three nodes are online, and one spare node remains cordoned.",
    transcript: [
      {
        role: "automation",
        text: "Refresh the homelab inventory and report what changed since the previous run.",
      },
      {
        role: "tool",
        name: "kubernetes.list_pods",
        text: "Input: all namespaces\nResult: 46 pods running across three active nodes. The spare node has no scheduled workloads.",
      },
      {
        role: "agent",
        text: "Three nodes are online and all 46 pods are running. The spare node is still cordoned from yesterday’s maintenance. There are no workload changes to report.",
      },
    ],
    events: [
      ["08:00", "Run started", "Invoked by the daily schedule."],
      [
        "08:01",
        "Inventory recorded",
        "No workload changes since the previous run.",
      ],
    ],
  },
  {
    id: "backup-0730",
    automation: "nas-backup-digest",
    agent: "storage",
    trigger: "Schedule",
    date: "Today, 07:30",
    daysAgo: 0,
    activeSeconds: 68,
    state: "Succeeded",
    summary: "The offsite backup completed and its checksum matched.",
    transcript: [
      {
        role: "automation",
        text: "Check overnight backup results and flag missed jobs or checksum errors.",
      },
      {
        role: "tool",
        name: "storage.list_snapshots",
        text: "Input: offsite backup pool\nResult: snapshot completed at 03:42 UTC; checksum verification passed.",
      },
      {
        role: "agent",
        text: "The offsite backup finished at 03:42 UTC. Its checksum matches, and no overnight jobs were missed. The next verification run is on Friday.",
      },
    ],
    events: [
      ["07:30", "Run started", "Invoked by the daily schedule."],
      [
        "07:31",
        "Backup verified",
        "The offsite snapshot finished at 03:42 UTC and passed verification.",
      ],
    ],
  },
  {
    id: "media-0600",
    automation: "jellyfin-audit",
    agent: "media",
    trigger: "Schedule",
    date: "4 days ago, 06:00",
    daysAgo: 4,
    activeSeconds: 120,
    state: "Failed",
    summary: "Jellyfin was unreachable. The audit could not read the library.",
    transcript: [
      {
        role: "automation",
        text: "Find duplicate media and missing subtitles. Summarize the findings.",
      },
      {
        role: "tool",
        name: "jellyfin.list_collections",
        text: "Result: connection timed out. A retry also timed out.",
      },
      {
        role: "agent",
        text: "Jellyfin did not respond, so I couldn’t inspect the library for duplicates or subtitles. I did not change any files.",
      },
    ],
    events: [
      ["06:00", "Run started", "Invoked by the weekly schedule."],
      [
        "06:02",
        "Run failed",
        "The Jellyfin connection timed out. No changes were made.",
      ],
    ],
  },
  {
    id: "inventory-previous",
    automation: "inventory-refresh",
    agent: "homelab",
    trigger: "Schedule",
    date: "Yesterday, 08:00",
    daysAgo: 1,
    activeSeconds: 45,
    state: "Succeeded",
    summary: "The spare node was cordoned during planned maintenance.",
    transcript: [
      {
        role: "automation",
        text: "Refresh the homelab inventory and report what changed since the previous run.",
      },
      {
        role: "tool",
        name: "kubernetes.get_events",
        text: "Result: the spare node was marked unschedulable during planned maintenance.",
      },
      {
        role: "agent",
        text: "The spare node is now cordoned. All active workloads stayed healthy, with no pending pods.",
      },
    ],
    events: [
      ["08:00", "Run started", "Invoked by the daily schedule."],
      [
        "08:01",
        "Inventory recorded",
        "The spare node is cordoned; active workloads remain healthy.",
      ],
    ],
  },
  {
    id: "media-previous",
    automation: "jellyfin-audit",
    agent: "media",
    trigger: "Schedule",
    date: "11 days ago, 06:00",
    daysAgo: 11,
    activeSeconds: 81,
    state: "Succeeded",
    summary:
      "The agent audited the library and reported two missing subtitle tracks.",
    transcript: [
      {
        role: "automation",
        text: "Find duplicate media and missing subtitles. Summarize the findings.",
      },
      {
        role: "tool",
        name: "jellyfin.list_collections",
        text: "Result: all collections reachable. Two episodes have no English subtitle track.",
      },
      {
        role: "agent",
        text: "Two episodes are missing English subtitles. No duplicates were found, and I did not modify any files.",
      },
    ],
    events: [
      ["06:00", "Run started", "Invoked by the weekly schedule."],
      [
        "06:01",
        "Audit completed",
        "Two missing subtitle tracks were reported.",
      ],
    ],
  },
  {
    id: "backup-previous",
    automation: "nas-backup-digest",
    agent: "storage",
    trigger: "Schedule",
    date: "14 days ago, 07:30",
    daysAgo: 14,
    activeSeconds: 38,
    state: "Succeeded",
    summary: "The overnight snapshots passed verification.",
    transcript: [
      {
        role: "automation",
        text: "Check overnight backup results and flag missed jobs or checksum errors.",
      },
      {
        role: "tool",
        name: "storage.list_snapshots",
        text: "Result: both overnight snapshots passed verification.",
      },
      {
        role: "agent",
        text: "Both overnight snapshots passed verification. No jobs were missed.",
      },
    ],
    events: [
      ["07:30", "Run started", "Invoked by the daily schedule."],
      ["07:31", "Snapshots verified", "Both checksums matched."],
    ],
  },
];
