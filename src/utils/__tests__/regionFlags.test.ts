import { describe, expect, it } from 'vitest';
import {
  COMMON_REGIONS,
  applyRegionFlag,
  findRegionByCode,
  flagEmojiToIso,
  isoToFlagEmoji,
  parseLeadingFlag,
  searchRegions,
} from '../regionFlags';

describe('regionFlags utilities', () => {
  it('deterministically maps ISO codes to Unicode regional-indicator flags and back', () => {
    expect(isoToFlagEmoji('HK')).toBe('🇭🇰');
    expect(isoToFlagEmoji('jp')).toBe('🇯🇵');
    expect(isoToFlagEmoji('SG')).toBe('🇸🇬');
    expect(isoToFlagEmoji('US')).toBe('🇺🇸');
    expect(flagEmojiToIso('🇭🇰')).toBe('HK');
    expect(flagEmojiToIso('🇯🇵')).toBe('JP');
    expect(flagEmojiToIso('🚀')).toBeNull();
    expect(flagEmojiToIso('HK')).toBeNull();
    expect(() => isoToFlagEmoji('USA')).toThrow();
    expect(() => isoToFlagEmoji('1A')).toThrow();
  });

  it('recognizes existing leading flags with or without spaces and ignores non-flag emojis', () => {
    expect(parseLeadingFlag('🇭🇰 HK-01')).toEqual({ code: 'HK', flag: '🇭🇰', rest: 'HK-01' });
    expect(parseLeadingFlag('🇯🇵  Tokyo-02')).toEqual({ code: 'JP', flag: '🇯🇵', rest: 'Tokyo-02' });
    expect(parseLeadingFlag('🇸🇬SG-Compact')).toEqual({ code: 'SG', flag: '🇸🇬', rest: 'SG-Compact' });
    expect(parseLeadingFlag('🇮🇸 Iceland-01')).toEqual({ code: 'IS', flag: '🇮🇸', rest: 'Iceland-01' });
    expect(parseLeadingFlag('Relay-Entry')).toEqual({ code: null, flag: null, rest: 'Relay-Entry' });
    expect(parseLeadingFlag('🚀 Fast-Node')).toEqual({ code: null, flag: null, rest: '🚀 Fast-Node' });
  });

  it('adds, replaces, and clears leading flags without duplication', () => {
    expect(applyRegionFlag('HK-01', 'HK')).toBe('🇭🇰 HK-01');
    expect(applyRegionFlag('🇭🇰 HK-01', 'JP')).toBe('🇯🇵 HK-01');
    expect(applyRegionFlag('🇭🇰HK-01', 'US')).toBe('🇺🇸 HK-01');
    expect(applyRegionFlag('🇯🇵 Tokyo-01', null)).toBe('Tokyo-01');
    expect(applyRegionFlag('🇸🇬SG-01', null)).toBe('SG-01');
    expect(applyRegionFlag('Plain-Node', null)).toBe('Plain-Node');
    expect(applyRegionFlag('', 'SG')).toBe('🇸🇬');
  });

  it('searches common regions by ISO code, Chinese/English names, aliases, and flag emoji', () => {
    expect(COMMON_REGIONS.length).toBeGreaterThanOrEqual(40);
    expect(searchRegions('us')[0]?.code).toBe('US');
    expect(searchRegions('日本')[0]?.code).toBe('JP');
    expect(searchRegions('Hong Kong')[0]?.code).toBe('HK');
    expect(searchRegions('UK')[0]?.code).toBe('GB');
    expect(searchRegions('狮城')[0]?.code).toBe('SG');
    expect(searchRegions('🇯🇵')[0]?.code).toBe('JP');
    expect(searchRegions('does-not-exist-xyz')).toEqual([]);
    expect(findRegionByCode('tw')?.zh).toBe('中国台湾');
    expect(findRegionByCode('ZZ')).toBeUndefined();
  });
});
