// What the window shows of a name or a text that somebody else wrote. A name must not look like another
// one, so what cannot be seen in it, or turns the direction of the text, stands there as <U+202E>.
// Only for the eye: the daemon always gets the name itself.

/** First what is seen after all: the three flags made of tags, and a sign shown as an emoji. Then single characters. */
const UNSEEN = new RegExp([
  String.raw`\u{1F3F4}\u{E0067}\u{E0062}(?:\u{E0065}\u{E006E}\u{E0067}|\u{E0073}\u{E0063}\u{E0074}|\u{E0077}\u{E006C}\u{E0073})\u{E007F}`,
  String.raw`\p{Extended_Pictographic}\uFE0F`, String.raw`[0-9#*]\uFE0F(?=\u20E3)`,
  String.raw`[\p{Default_Ignorable_Code_Point}\p{Cc}\p{Cf}\p{Zl}\p{Zp}\u00A0]`,
].join('|'), 'gu');
/** For Unicode these are like the unseen ones, but they are signs in Arabic, Syriac and Kaithi. */
const SIGN = /[\u0600-\u0605\u06DD\u070F\u0890\u0891\u08E2\u{110BD}\u{110CD}]/u;
/** After one of these a joiner builds an emoji or a letter; after others nobody would notice it. */
const JOINED = /(?:\p{Extended_Pictographic}\uFE0F?|\p{Emoji_Modifier}|(?!\p{Default_Ignorable_Code_Point})[\p{M}\p{L}])$/u;
const UNJOINED = /[\p{sc=Latin}\p{sc=Greek}\p{sc=Cyrillic}\p{sc=Han}\p{sc=Hiragana}\p{sc=Katakana}\p{sc=Hangul}]$/u;
/** Blanks at the end of a name in a path, or all of it. */
const BLANKS = /[\p{Zs}\u2800]+(?=\/|$)/gu;

const written = (c: string) => `<U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}>`;

function marked(text: string, keep = ''): string {
  return text.replace(UNSEEN, (c, at: number) => {
    if ([...c].length > 1 || SIGN.test(c) || keep.includes(c)) return c;
    if (c === '\u200C' || c === '\u200D') {
      const before = text.slice(Math.max(0, at - 4), at);
      if (JOINED.test(before) && !UNJOINED.test(before)) return c;
    }
    return written(c);
  });
}

/** The name or path of a file as it is shown. */
export function shownName(name: string): string {
  return marked(name.replace(BLANKS, (blanks) => [...blanks].map(written).join('')));
}

/** A sentence, for example of the daemon, that can have names in it. */
export function shownText(text: string): string {
  return marked(text, '\n\r\t');
}
