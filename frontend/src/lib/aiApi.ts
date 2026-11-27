import { Service as AppService } from '@bindings/github.com/cooper/lalinterm/internal/app'

import type { AiApi } from '../stores/ai'

export function createAiApi(): AiApi {
  return {
    async run(input) {
      return await AppService.AIChat(
        input.turnID,
        input.paneID,
        input.prompt,
        input.attachments,
        input.consent,
      )
    },
    async cancel(turnID) {
      await AppService.AICancel(turnID)
    },
    async clearConversation(paneID) {
      await AppService.AIConversationClear(paneID)
    },
    async respondApproval(id, approved, remember) {
      await AppService.AIApprovalRespond(id, approved, remember)
    },
    async listProfiles() {
      return (await AppService.AIProfileList()) ?? []
    },
    async saveProfile(input) {
      return input.id
        ? await AppService.AIProfileUpdate(input)
        : await AppService.AIProfileCreate(input)
    },
    async deleteProfile(id) {
      await AppService.AIProfileDelete(id)
    },
    async listHistory() {
      return (await AppService.AIHistoryList()) ?? []
    },
    async deleteHistory(id) {
      await AppService.AIHistoryDelete(id)
    },
    async clearHistory() {
      await AppService.AIHistoryClear()
    },
    async updateHistorySummary(id, summary) {
      await AppService.AIHistoryUpdateSummary(id, summary)
    },
    async getNote(hostID) {
      return await AppService.AINoteGet(hostID)
    },
    async setNote(hostID, note) {
      await AppService.AINoteSet(hostID, note)
    },
  }
}
