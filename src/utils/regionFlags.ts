// Country/region flag prefix helpers for Mihomo client proxy node names.
//
// Flags are represented strictly as standard Unicode Regional Indicator pairs
// (U+1F1E6..U+1F1FF) prefixed onto the proxy `name` string — no synthetic YAML
// fields (`country`, `icon`, etc.) are added to nodes.

export interface RegionFlagEntry {
  code: string; // Uppercase ISO 3166-1 alpha-2 code (e.g. "HK", "JP")
  flag: string; // Deterministic Unicode regional-indicator emoji pair
  zh: string;
  en: string;
  aliases?: string[];
}

export interface ParsedLeadingFlag {
  code: string | null;
  flag: string | null;
  rest: string;
}

const REGIONAL_INDICATOR_START = 0x1f1e6; // 🇦
const REGIONAL_INDICATOR_END = 0x1f1ff; // 🇿
const ASCII_UPPER_A = 0x41;

function isRegionalIndicator(codePoint: number | undefined): codePoint is number {
  return (
    codePoint !== undefined &&
    codePoint >= REGIONAL_INDICATOR_START &&
    codePoint <= REGIONAL_INDICATOR_END
  );
}

/**
 * Deterministically converts a 2-letter uppercase ISO 3166-1 alpha-2 code
 * (e.g. "JP") into its Unicode regional-indicator flag emoji ("🇯🇵").
 */
export function isoToFlagEmoji(isoCode: string): string {
  const normalized = isoCode.trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(normalized)) {
    throw new Error(`Invalid ISO 3166-1 alpha-2 region code: ${isoCode}`);
  }
  const cp1 = REGIONAL_INDICATOR_START + (normalized.charCodeAt(0) - ASCII_UPPER_A);
  const cp2 = REGIONAL_INDICATOR_START + (normalized.charCodeAt(1) - ASCII_UPPER_A);
  return String.fromCodePoint(cp1, cp2);
}

/**
 * Decodes a 2-character Unicode regional-indicator flag emoji back to its
 * uppercase ISO 3166-1 alpha-2 code, or returns null if not a valid flag pair.
 */
export function flagEmojiToIso(flag: string): string | null {
  const codePoints = Array.from(flag);
  if (codePoints.length !== 2) return null;
  const cp1 = codePoints[0].codePointAt(0);
  const cp2 = codePoints[1].codePointAt(0);
  if (!isRegionalIndicator(cp1) || !isRegionalIndicator(cp2)) return null;
  return (
    String.fromCharCode(ASCII_UPPER_A + (cp1 - REGIONAL_INDICATOR_START)) +
    String.fromCharCode(ASCII_UPPER_A + (cp2 - REGIONAL_INDICATOR_START))
  );
}

/**
 * Recognizes a leading Unicode regional-indicator flag pair on a node name.
 * Handles both spaced ("🇭🇰 HK-01", "🇭🇰  HK-01") and unspaced ("🇭🇰HK-01") prefixes.
 * Returns `{ code: null, flag: null, rest: name }` when no leading flag exists.
 */
export function parseLeadingFlag(name: string): ParsedLeadingFlag {
  const trimmedStart = name.trimStart();
  const cp1 = trimmedStart.codePointAt(0);
  if (!isRegionalIndicator(cp1)) {
    return { code: null, flag: null, rest: name };
  }
  // Astral plane regional indicators occupy 2 UTF-16 code units each.
  const cp2 = trimmedStart.codePointAt(2);
  if (!isRegionalIndicator(cp2)) {
    return { code: null, flag: null, rest: name };
  }
  const flag = String.fromCodePoint(cp1, cp2);
  const code =
    String.fromCharCode(ASCII_UPPER_A + (cp1 - REGIONAL_INDICATOR_START)) +
    String.fromCharCode(ASCII_UPPER_A + (cp2 - REGIONAL_INDICATOR_START));
  const rest = trimmedStart.slice(4).replace(/^\s+/, '');
  return { code, flag, rest };
}

/**
 * Explicitly applies, replaces, or clears a leading regional-indicator flag on
 * a node name without duplicating an existing leading flag.
 *
 * - Pass `isoCode = null` to remove any existing leading flag cleanly.
 * - Pass a 2-letter ISO code (e.g. "JP") to add or replace the leading flag.
 */
export function applyRegionFlag(name: string, isoCode: string | null): string {
  const parsed = parseLeadingFlag(name);
  const baseName = parsed.code !== null ? parsed.rest : name.trimStart();

  if (isoCode === null) {
    return baseName;
  }

  const flag = isoToFlagEmoji(isoCode);
  return baseName.length > 0 ? `${flag} ${baseName}` : flag;
}

interface RawRegionDef {
  code: string;
  zh: string;
  en: string;
  aliases?: string[];
}

const RAW_REGIONS: RawRegionDef[] = [
  { code: 'HK', zh: '中国香港', en: 'Hong Kong', aliases: ['香港', 'xianggang'] },
  { code: 'TW', zh: '中国台湾', en: 'Taiwan', aliases: ['台湾', 'taipei', '台北'] },
  { code: 'SG', zh: '新加坡', en: 'Singapore', aliases: ['狮城', 'xinjiapo'] },
  { code: 'JP', zh: '日本', en: 'Japan', aliases: ['东京', '大阪', 'tokyo', 'osaka'] },
  { code: 'KR', zh: '韩国', en: 'South Korea', aliases: ['首尔', 'korea', 'seoul'] },
  { code: 'US', zh: '美国', en: 'United States', aliases: ['usa', 'america', '洛杉矶', '硅谷'] },
  { code: 'GB', zh: '英国', en: 'United Kingdom', aliases: ['uk', 'britain', 'england', 'london', '伦敦'] },
  { code: 'DE', zh: '德国', en: 'Germany', aliases: ['法兰克福', 'frankfurt'] },
  { code: 'FR', zh: '法国', en: 'France', aliases: ['巴黎', 'paris'] },
  { code: 'NL', zh: '荷兰', en: 'Netherlands', aliases: ['holland', 'amsterdam', '阿姆斯特丹'] },
  { code: 'CA', zh: '加拿大', en: 'Canada', aliases: ['多伦多', '温哥华', 'toronto', 'vancouver'] },
  { code: 'AU', zh: '澳大利亚', en: 'Australia', aliases: ['澳洲', '悉尼', 'sydney'] },
  { code: 'MO', zh: '中国澳门', en: 'Macau', aliases: ['澳门', 'macao'] },
  { code: 'CN', zh: '中国大陆', en: 'China', aliases: ['中国', '大陆', 'mainland'] },
  { code: 'MY', zh: '马来西亚', en: 'Malaysia', aliases: ['大马', '吉隆坡'] },
  { code: 'TH', zh: '泰国', en: 'Thailand', aliases: ['曼谷', 'bangkok'] },
  { code: 'VN', zh: '越南', en: 'Vietnam', aliases: ['胡志明', '河内'] },
  { code: 'PH', zh: '菲律宾', en: 'Philippines', aliases: ['马尼拉', 'manila'] },
  { code: 'ID', zh: '印度尼西亚', en: 'Indonesia', aliases: ['印尼', '雅加达'] },
  { code: 'IN', zh: '印度', en: 'India', aliases: ['孟买', 'mumbai'] },
  { code: 'RU', zh: '俄罗斯', en: 'Russia', aliases: ['莫斯科', 'moscow'] },
  { code: 'TR', zh: '土耳其', en: 'Turkey', aliases: ['turkiye', '伊斯坦布尔'] },
  { code: 'AE', zh: '阿联酋', en: 'United Arab Emirates', aliases: ['uae', '迪拜', 'dubai'] },
  { code: 'IL', zh: '以色列', en: 'Israel' },
  { code: 'CH', zh: '瑞士', en: 'Switzerland', aliases: ['苏黎世', 'zurich'] },
  { code: 'SE', zh: '瑞典', en: 'Sweden', aliases: ['斯德哥尔摩'] },
  { code: 'NO', zh: '挪威', en: 'Norway', aliases: ['奥斯陆'] },
  { code: 'FI', zh: '芬兰', en: 'Finland', aliases: ['赫尔辛基'] },
  { code: 'DK', zh: '丹麦', en: 'Denmark' },
  { code: 'IE', zh: '爱尔兰', en: 'Ireland', aliases: ['都柏林', 'dublin'] },
  { code: 'IT', zh: '意大利', en: 'Italy', aliases: ['米兰', 'milan'] },
  { code: 'ES', zh: '西班牙', en: 'Spain', aliases: ['马德里'] },
  { code: 'PT', zh: '葡萄牙', en: 'Portugal' },
  { code: 'PL', zh: '波兰', en: 'Poland', aliases: ['华沙'] },
  { code: 'CZ', zh: '捷克', en: 'Czechia', aliases: ['czech', '布拉格'] },
  { code: 'AT', zh: '奥地利', en: 'Austria', aliases: ['维也纳'] },
  { code: 'BE', zh: '比利时', en: 'Belgium' },
  { code: 'LU', zh: '卢森堡', en: 'Luxembourg' },
  { code: 'RO', zh: '罗马尼亚', en: 'Romania' },
  { code: 'UA', zh: '乌克兰', en: 'Ukraine' },
  { code: 'NZ', zh: '新西兰', en: 'New Zealand', aliases: ['奥克兰'] },
  { code: 'BR', zh: '巴西', en: 'Brazil', aliases: ['圣保罗'] },
  { code: 'AR', zh: '阿根廷', en: 'Argentina' },
  { code: 'CL', zh: '智利', en: 'Chile' },
  { code: 'MX', zh: '墨西哥', en: 'Mexico' },
  { code: 'ZA', zh: '南非', en: 'South Africa' },
];

export const COMMON_REGIONS: readonly RegionFlagEntry[] = RAW_REGIONS.map((item) => ({
  ...item,
  flag: isoToFlagEmoji(item.code),
}));

const REGION_BY_CODE: ReadonlyMap<string, RegionFlagEntry> = new Map(
  COMMON_REGIONS.map((region) => [region.code, region]),
);

export function findRegionByCode(code: string | null | undefined): RegionFlagEntry | undefined {
  if (!code) return undefined;
  return REGION_BY_CODE.get(code.trim().toUpperCase());
}

/**
 * Searches common regions by ISO code, Chinese name, English name, alias, or flag emoji.
 * Exact ISO code matches are ranked first so e.g. "US" appears above "Australia".
 */
export function searchRegions(query: string): RegionFlagEntry[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...COMMON_REGIONS];

  const scored: Array<{ region: RegionFlagEntry; rank: number }> = [];
  for (const region of COMMON_REGIONS) {
    const codeLower = region.code.toLowerCase();
    const zhLower = region.zh.toLowerCase();
    const enLower = region.en.toLowerCase();
    const aliases = (region.aliases ?? []).map((a) => a.toLowerCase());

    if (codeLower === q || region.flag === query.trim()) {
      scored.push({ region, rank: 0 });
    } else if (
      codeLower.startsWith(q) ||
      zhLower.startsWith(q) ||
      enLower.startsWith(q) ||
      aliases.some((a) => a === q || a.startsWith(q))
    ) {
      scored.push({ region, rank: 1 });
    } else if (
      zhLower.includes(q) ||
      enLower.includes(q) ||
      aliases.some((a) => a.includes(q))
    ) {
      scored.push({ region, rank: 2 });
    }
  }

  scored.sort((a, b) => a.rank - b.rank);
  return scored.map((entry) => entry.region);
}
