import { ConnectError } from "@connectrpc/connect";
import type { JsonObject } from "@bufbuild/protobuf";
import { clients } from "$lib/api/clients";
import type { Automation } from "$lib/gen/harness/v1/automation_pb";

export const automations = {
  list: (pageToken = "") =>
    clients.automation.listAutomations({ pageSize: 100, pageToken }),
  get: async (automationId: string) =>
    (await clients.automation.getAutomation({ automationId })).automation,
  create: async (automation: Automation) =>
    (await clients.automation.createAutomation({ automation })).automation,
  update: async (automation: Automation) =>
    (await clients.automation.updateAutomation({ automation })).automation,
  delete: (automationId: string) =>
    clients.automation.deleteAutomation({ automationId }),
  pause: (automationId: string, paused: boolean) =>
    clients.automation.pauseAutomation({ automationId, paused }),
  rotate: (automationId: string) =>
    clients.automation.rotateWebhookSecret({ automationId }),
  test: (automationId: string, samplePayload?: JsonObject) =>
    clients.automation.testAutomation({ automationId, samplePayload }),
  runs: (automationId: string, pageToken = "") =>
    clients.automation.listAutomationRuns({
      automationId,
      pageSize: 100,
      pageToken,
    }),
};
export function automationError(error: unknown): string {
  return (
    ConnectError.from(error).rawMessage ||
    "Unable to complete automation request."
  );
}
