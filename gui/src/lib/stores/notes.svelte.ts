// Notes are hints the daemon attaches to an answer (Blackup-Note headers).
export const notes = $state({ list: [] as string[] });

export function setNotes(list: string[]): void {
  notes.list = [...list];
}

export function clearNotes(): void {
  notes.list = [];
}
