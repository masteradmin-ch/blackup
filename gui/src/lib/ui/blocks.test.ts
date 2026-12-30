import { tick } from 'svelte';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { text } from '../../test/snippet';
import Icon, { ICONS, type IconName } from './Icon.svelte';
import Menu from './Menu.svelte';
import Panel from './Panel.svelte';
import Phrase from './Phrase.svelte';
import Tabs from './Tabs.svelte';

describe('Panel', () => {
  it('is a region named by its title, with the hint', () => {
    render(Panel, { props: { title: 'Traffic', hint: 'Slows blackup down.', children: text('body') } });
    const region = screen.getByRole('region', { name: 'Traffic' });
    expect(region).toHaveTextContent('Slows blackup down.');
    expect(region).toHaveTextContent('body');
    expect(screen.getByRole('heading', { level: 2, name: 'Traffic' })).toBeInTheDocument();
  });

  it('has no empty heading without a title', () => {
    render(Panel, { props: { testid: 'p', children: text('body') } });
    expect(screen.getByTestId('p')).toHaveTextContent('body');
    expect(screen.queryByRole('heading')).toBeNull();
  });
});

describe('Icon', () => {
  it('draws every icon, hidden from screen readers', () => {
    for (const name of Object.keys(ICONS) as IconName[]) {
      const { container, unmount } = render(Icon, { props: { name } });
      expect(container.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
      expect(container.querySelector('path')?.getAttribute('d')).toBe(ICONS[name]);
      unmount();
    }
  });
});

describe('Tabs', () => {
  const tabs = [
    { id: 'devices', label: 'Devices', href: '#/pool/p1' },
    { id: 'conflicts', label: 'Conflicts (1)', href: '#/pool/p1/conflicts' },
    { id: 'settings', label: 'Settings', href: '#/pool/p1/settings' },
  ];
  const tab = (name: string) => screen.getByRole('tab', { name });

  it('marks the current tab, the only one in the tab order', () => {
    render(Tabs, { props: { tabs, current: 'conflicts', label: 'Pool' } });
    expect(screen.getByRole('tablist', { name: 'Pool' })).toBeInTheDocument();
    expect(screen.getAllByRole('tab').map((t) => [t.getAttribute('href'), t.getAttribute('aria-selected'), t.tabIndex])).toEqual([
      ['#/pool/p1', 'false', -1], ['#/pool/p1/conflicts', 'true', 0], ['#/pool/p1/settings', 'false', -1],
    ]);
  });

  it('belongs to what it shows, and a tab may have a test ID of its own', () => {
    render(Tabs, { props: { tabs: tabs.map((x) => (x.id === 'settings' ? { ...x, testid: 'pool-settings' } : x)), current: 'settings', panel: 'box' } });
    expect(screen.getByTestId('pool-settings')).toBe(tab('Settings'));
    expect(screen.getByTestId('tab-devices')).toBe(tab('Devices'));
    expect(tab('Settings')).toHaveAttribute('aria-controls', 'box');
    expect(tab('Settings')).toHaveAttribute('id', 'box-tab-settings');
    expect(tab('Devices')).not.toHaveAttribute('aria-controls'); // what it would show is not there
  });

  it('stays reachable by keyboard with an unknown current tab', () => {
    render(Tabs, { props: { tabs, current: 'gone' } });
    expect(tab('Devices').tabIndex).toBe(0);
  });

  it('moves with the arrow keys, Home and End', async () => {
    render(Tabs, { props: { tabs, current: 'devices' } });
    tab('Devices').focus();
    for (const [key, to] of [
      ['ArrowRight', 'Conflicts (1)'], ['ArrowRight', 'Settings'], ['ArrowRight', 'Devices'],
      ['ArrowLeft', 'Settings'], ['Home', 'Devices'], ['End', 'Settings'],
    ] as const) {
      await fireEvent.keyDown(document.activeElement!, { key });
      expect(tab(to)).toHaveFocus();
    }
    // the page changes only with Enter (the link itself) or Space
    expect(tab('Devices')).toHaveAttribute('aria-selected', 'true');
  });

  it('opens the focused tab with Space', async () => {
    render(Tabs, { props: { tabs, current: 'devices' } });
    const clicked = vi.fn((e: Event) => e.preventDefault());
    tab('Settings').addEventListener('click', clicked);
    tab('Settings').focus();
    await fireEvent.keyDown(tab('Settings'), { key: ' ' });
    expect(clicked).toHaveBeenCalledOnce();
  });

  it('leaves shortcuts with a modifier alone', async () => {
    render(Tabs, { props: { tabs, current: 'devices' } });
    tab('Devices').focus();
    await fireEvent.keyDown(tab('Devices'), { key: 'ArrowRight', altKey: true });
    expect(tab('Devices')).toHaveFocus();
  });
});

describe('Menu', () => {
  const items = [
    { id: '1h', label: '1 hour' },
    { id: 'morning', label: 'Until tomorrow morning' },
    { id: 'resume', label: 'Until I resume' },
  ];
  const setup = (over = {}) => {
    const onpick = vi.fn();
    render(Menu, { props: { label: 'Pause', items, onpick, ...over } });
    return onpick;
  };
  const trigger = () => screen.getByRole('button', { name: 'Pause' });
  const item = (name: string) => screen.getByRole('menuitem', { name });
  const press = (key: string) => fireEvent.keyDown(document.activeElement!, { key });

  it('opens by click with the first item focused', async () => {
    setup();
    expect(trigger()).toHaveAttribute('aria-haspopup', 'menu');
    expect(trigger()).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('menu')).toBeNull();
    await fireEvent.click(trigger());
    expect(trigger()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('menu', { name: 'Pause' })).toBeInTheDocument();
    expect(item('1 hour')).toHaveFocus();
    await fireEvent.click(trigger());
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('opens and moves by keyboard', async () => {
    setup();
    trigger().focus();
    await press('ArrowUp');
    expect(item('Until I resume')).toHaveFocus();
    for (const [key, to] of [
      ['ArrowDown', '1 hour'], ['ArrowDown', 'Until tomorrow morning'], ['ArrowUp', '1 hour'],
      ['ArrowUp', 'Until I resume'], ['Home', '1 hour'], ['End', 'Until I resume'],
    ] as const) {
      await press(key);
      expect(item(to)).toHaveFocus();
    }
    await press('Escape');
    await press('ArrowDown');
    expect(item('1 hour')).toHaveFocus();
  });

  it('marks the current choice, if there is one to mark', async () => {
    setup({ items: [{ id: 'a', label: 'Light', checked: false }, { id: 'b', label: 'Dark', checked: true }] });
    await fireEvent.click(trigger());
    const [light, dark] = screen.getAllByRole('menuitemradio');
    expect(light).toHaveAttribute('aria-checked', 'false');
    expect(light!.querySelector('svg')).toBeNull();
    expect(dark).toHaveAttribute('aria-checked', 'true');
    expect(dark!.querySelector('path')).toHaveAttribute('d', ICONS.check);
    expect(light).toHaveFocus();
    await press('ArrowDown');
    expect(dark).toHaveFocus();
  });

  it('Escape closes only the menu and gives the focus back', async () => {
    const onpick = setup();
    const outer = vi.fn();
    document.body.addEventListener('keydown', outer);
    try {
      await fireEvent.click(trigger());
      await press('Escape');
    } finally {
      document.body.removeEventListener('keydown', outer);
    }
    expect(screen.queryByRole('menu')).toBeNull();
    expect(trigger()).toHaveFocus();
    expect(onpick).not.toHaveBeenCalled();
    expect(outer).not.toHaveBeenCalled(); // a dialog around it stays open
  });

  it('picks once, closed and with the focus back, so the action may move it', async () => {
    const seen: unknown[] = [];
    setup({ onpick: (id: string) => seen.push([id, document.activeElement === trigger()]) });
    await fireEvent.click(trigger());
    await fireEvent.click(item('Until tomorrow morning'));
    expect(seen).toEqual([['morning', true]]);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('closes on Tab and on a press outside, not on one inside', async () => {
    setup();
    await fireEvent.click(trigger());
    await fireEvent.pointerDown(item('1 hour'));
    expect(screen.getByRole('menu')).toBeInTheDocument();
    await fireEvent.pointerDown(document.body);
    expect(screen.queryByRole('menu')).toBeNull();
    await fireEvent.click(trigger());
    await press('Tab');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(trigger()).toHaveFocus(); // the browser moves on from here
    await fireEvent.click(trigger());
    await fireEvent.keyDown(document.activeElement!, { key: 'Unidentified', code: 'Tab', shiftKey: true }); // Shift+Tab in WebKitGTK
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('stays open and follows its button when the page scrolls', async () => {
    setup();
    await fireEvent.click(trigger());
    vi.spyOn(trigger(), 'getBoundingClientRect').mockReturnValue(new DOMRect(40, 100, 80, 44));
    await fireEvent.scroll(document.body);
    expect(screen.getByRole('menu').parentElement).toHaveStyle({ left: '40px', top: '148px' });
  });

  it('opens upwards from a button at the bottom of the window', async () => {
    setup();
    vi.spyOn(trigger(), 'getBoundingClientRect').mockReturnValue(new DOMRect(40, innerHeight - 60, 80, 44));
    vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(200); // jsdom has no layout
    await fireEvent.click(trigger());
    const { style } = screen.getByRole('menu').parentElement!;
    expect([style.top, style.bottom, style.maxHeight]).toEqual(['', '64px', `${innerHeight - 68}px`]);
  });

  it('closes when disabled while open', async () => {
    const { rerender } = render(Menu, { props: { label: 'Pause', items, onpick: vi.fn() } });
    await fireEvent.click(trigger());
    await rerender({ disabled: true });
    expect(screen.queryByRole('menu')).toBeNull();
    await rerender({ disabled: false });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('keeps the focus on its button when it is disabled while open or focused', async () => {
    const { rerender } = render(Menu, { props: { label: 'Pause', items, onpick: vi.fn() } });
    await fireEvent.click(trigger());
    await rerender({ disabled: true });
    expect(trigger()).toHaveFocus();
    await press('ArrowDown');
    expect(screen.queryByRole('menu')).toBeNull();
    document.body.appendChild(document.createElement('input')).focus();
    const other = document.activeElement;
    await rerender({ disabled: false });
    await rerender({ disabled: true });
    expect(other).toHaveFocus();
    other!.remove();
  });

  it('goes to the first entry when the focused one is gone', async () => {
    const { rerender } = render(Menu, { props: { label: 'Pause', items, onpick: vi.fn() } });
    await fireEvent.click(trigger());
    await press('End');
    await rerender({ items: items.slice(0, 2) });
    expect(item('1 hour')).toHaveFocus();
  });

  it('says more below its entries', async () => {
    setup({ note: 'Saves battery.' });
    await fireEvent.click(trigger());
    expect(screen.getByRole('menu')).toHaveAccessibleDescription('Saves battery.');
    expect(screen.getByRole('menu')).not.toHaveTextContent('Saves battery.'); // it is no entry
  });

  it('picks nothing once disabled, even before it has closed', async () => {
    const onpick = vi.fn();
    const { rerender } = render(Menu, { props: { label: 'Pause', items, onpick } });
    await fireEvent.click(trigger());
    const entry = item('1 hour');
    const done = rerender({ disabled: true });
    entry.click();
    await done;
    expect(onpick).not.toHaveBeenCalled();
  });

  it('does not open while disabled', async () => {
    setup({ disabled: true });
    expect(trigger()).toHaveAttribute('aria-disabled', 'true'); // not the attribute "disabled": it would lose the focus
    trigger().click(); // unlike fireEvent, as a user's click
    await tick();
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('Phrase', () => {
  it('isolates each name, whatever is in it', () => {
    const { container } = render(Phrase, { props: { text: (mark: (s: string) => string) => `From ${mark('a\u2069b')} to ${mark('')}${mark('1')}.` } });
    expect(container.textContent).toBe('From a\u2069b to 1.');
    expect([...container.querySelectorAll('bdi')].map((b) => b.textContent)).toEqual(['a\u2069b', '', '1']);
  });
});
