import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { setNotes } from '../../lib/stores/notes.svelte';
import { setLanguage } from '../../lib/i18n/index.svelte';
import NotesBar from './NotesBar.svelte';

describe('NotesBar', () => {
  it('shows the notes and hides them on dismiss', async () => {
    setLanguage('en', '');
    setNotes(['pool docs: folder is on a removable disk']);
    render(NotesBar);
    expect(screen.getByTestId('notes-bar')).toHaveTextContent('removable disk');
    await fireEvent.click(screen.getByText('Dismiss'));
    expect(screen.queryByTestId('notes-bar')).toBeNull();
  });
});
