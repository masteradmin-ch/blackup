import { describe, expect, it } from 'vitest';
import { shownName, shownText } from './shownName';

describe('shownName', () => {
  it.each([
    ['x\u202Egpj.exe', 'x<U+202E>gpj.exe'],
    ['a\u2067b\u2069', 'a<U+2067>b<U+2069>'],
    ['a\nb\tc\x1b', 'a<U+000A>b<U+0009>c<U+001B>'],
    ['a\u200Bb\uFEFF\u00AD', 'a<U+200B>b<U+FEFF><U+00AD>'],
    ['a\u200Db.txt', 'a<U+200D>b.txt'],
    ['\u200C', '<U+200C>'],
    ['a\u{E0041}', 'a<U+E0041>'],
    [' ', '<U+0020>'],
    ['a/ \u00A0/b', 'a/<U+0020><U+00A0>/b'],
    ['\u2800', '<U+2800>'],
    ['a\u2028b\u3164', 'a<U+2028>b<U+3164>'],
    ['a\uFE0E', 'a<U+FE0E>'], ['a\uFE0Fb', 'a<U+FE0F>b'], ['ا\uFE0F', 'ا<U+FE0F>'], ['a\u034Fb', 'a<U+034F>b'], ['a\u180Bb', 'a<U+180B>b'],
    ['a\u17B4b', 'a<U+17B4>b'], ['a\u{E0100}', 'a<U+E0100>'], ['a\u2065b', 'a<U+2065>b'], ['a\uFFF0b', 'a<U+FFF0>b'], ['a\u{E0080}b', 'a<U+E0080>b'],
    ['❤\uFE0F\uFE0F', '❤\uFE0F<U+FE0F>'], ['a\uFE0F\u200Db', 'a<U+FE0F><U+200D>b'], ['1\uFE0F.txt', '1<U+FE0F>.txt'],
    ['a\u00A0b', 'a<U+00A0>b'],
    ['a.txt ', 'a.txt<U+0020>'], ['Bills /a  ', 'Bills<U+0020>/a<U+0020><U+0020>'], ['a\u3000', 'a<U+3000>'],
    ['🏴\u{E0061}\u{E0062}\u{E007F}', '🏴<U+E0061><U+E0062><U+E007F>'], // no region: it looks like a plain black flag
    ['🏴\u{E0067}\u{E0062}\u{E0065}\u{E006E}\u{E0067}', '🏴<U+E0067><U+E0062><U+E0065><U+E006E><U+E0067>'], // not ended
  ])('marks what is not seen: %j', (name, shown) => expect(shownName(name)).toBe(shown));

  it.each([
    ['plain', 'Fähre 2026 (1).pdf'], ['spaces', ' a  b'], ['spaces in a path', ' a/ b/c'], ['ideographic space', 'a\u3000b'], ['nothing', ''], ['Arabic', 'ملف.txt'], ['Japanese', '写真.png'],
    ['family', '👨‍👩‍👧.jpg'], ['skin tone', '👩🏽‍💻'], ['with a variation selector', '❤️‍🔥'], ['heart', '❤️.txt'], ['keycap', '1️⃣'], ['Hangul', '한글.txt'],
    ['flag of Scotland', '🏴\u{E0067}\u{E0062}\u{E0073}\u{E0063}\u{E0074}\u{E007F}'],
    ['Persian', 'می\u200Cخواهم'], ['Hindi', 'क्\u200Dष'],
    ['flag of England', '🏴\u{E0067}\u{E0062}\u{E0065}\u{E006E}\u{E0067}\u{E007F}'], ['flag of Wales', '🏴\u{E0067}\u{E0062}\u{E0077}\u{E006C}\u{E0073}\u{E007F}'], ['black flag', '🏴'],
  ])('leaves alone: %s', (_, name) => expect(shownName(name)).toBe(name));

  it('in a text, blanks and line breaks are what they are', () => {
    expect(shownText('cannot open a\u202Eb: denied \nthen\ttab\r\n')).toBe('cannot open a<U+202E>b: denied \nthen\ttab\r\n');
  });
});
