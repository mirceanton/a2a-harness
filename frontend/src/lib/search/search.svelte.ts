/** Global open state for the ⌘K search dialog (mounted once in AppShell). */
class SearchDialogState {
  open = $state(false);
}

export const searchDialog = new SearchDialogState();

export function openSearch(): void {
  searchDialog.open = true;
}
