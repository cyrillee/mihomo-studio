import type {
  MihomoIR,
  NtpConfig,
  ProxyGroup,
  ProxyNode,
  ProxyProvider,
  Rule,
  RuleProvider,
} from './types';

// Everything mihomo resolves by name, handled in one place.
//
// The config is a small graph held together by strings: a rule names a policy,
// a RULE-SET rule names a provider, a provider names the proxy it downloads
// through, a group names its members and the proxy providers it pulls in. None
// of those are ids, so nothing breaks loudly when the far end goes away —
// mihomo just refuses to start, and reports the file rather than the line.
//
// Three jobs live here, in order below: asking what points at a name, rewriting
// every reference when a name changes, and checking that the whole graph still
// resolves before a config is allowed out of the editor.
//
// Deleting is the exception, and lives in the store: where a reference carries
// nothing but the name — a group's member list — the store drops it, because
// removing the name removes the whole entry and loses nothing.
//
// The queries take the collections they actually read rather than the whole IR,
// so a component can subscribe to those alone instead of re-rendering on every
// edit anywhere in the config.

// Outbounds that resolve without the config defining anything. mihomo puts
// them in its proxy table before it reads a line of `proxies:`, which is why
// they can be named anywhere a proxy can — as a rule's policy, and equally as a
// member of a group. A `select` offering DIRECT beside its nodes is the
// ordinary way to write "or send this out unproxied".
// Outbounds that resolve without the config defining anything, in the order
// mihomo's own documentation lists them.
export const BUILT_IN_OUTBOUNDS = [
  'DIRECT',
  'REJECT',
  'REJECT-DROP',
  'PASS',
  'PASS-RULE',
  'COMPATIBLE',
];

// Resolves too, but deliberately not offered: mihomo builds GLOBAL itself out
// of every proxy in the config, so it is a name a hand-written config may well
// use and this app should not call broken.
const IMPLICIT_OUTBOUNDS = ['GLOBAL'];

// A name that is already spoken for before the config is read, and so cannot be
// given to a proxy or a group.
//
// mihomo has the built-ins in its table by the time it parses `proxies:`, so a
// node called DIRECT is not a redefinition of DIRECT — it is a second entry
// under a taken name, and mihomo says so and stops. GLOBAL is taken as well,
// just later: it is built out of every proxy once the file is read, so a group
// of that name is either an error or quietly replaced, and neither is what
// anyone wanted.
export function isReservedName(name: string): boolean {
  return BUILT_IN_OUTBOUNDS.includes(name) || IMPLICIT_OUTBOUNDS.includes(name);
}

// A name the config itself defines: a proxy node, or a group.
//
// This is the question behind duplicate names and deletions — whether there is
// still an entry answering to the name — and not the question of whether a
// reference to it works, which is `outboundResolves` and takes in the built-ins
// too. Confusing the two is how a group listing REJECT came to be reported as a
// group listing something deleted.
export function nameResolvesIn(
  proxies: ProxyNode[],
  groups: ProxyGroup[],
  name: string
): boolean {
  return proxies.some((p) => p.name === name) || groups.some((g) => g.name === name);
}

// Whether a reference to this name finds anything: a group's member, a rule's
// policy. mihomo draws no distinction between those two — both are looked up in
// the one table of outbounds — so neither does this.
export function outboundResolves(
  proxies: ProxyNode[],
  groups: ProxyGroup[],
  name: string
): boolean {
  if (isReservedName(name)) return true;
  return nameResolvesIn(proxies, groups, name);
}

export function policyResolves(
  proxies: ProxyNode[],
  groups: ProxyGroup[],
  policy: string
): boolean {
  // An empty policy is a rule that is not finished yet, which is a different
  // complaint and one the form already makes. It stops here rather than in
  // `outboundResolves`: a member list has no half-written state — an entry is
  // added by name or not at all — so a blank one there is a broken config.
  if (!policy) return true;
  return outboundResolves(proxies, groups, policy);
}

export function providerExists(
  providers: Record<string, RuleProvider>,
  name: string
): boolean {
  return !!name && Object.prototype.hasOwnProperty.call(providers || {}, name);
}

// The same question for a proxy provider. Separate from `providerExists`
// because the two are separate namespaces in mihomo — one config can have a
// rule provider and a proxy provider both called `cn`, and neither shadows the
// other.
export function proxyProviderExists(
  providers: Record<string, ProxyProvider>,
  name: string
): boolean {
  return !!name && Object.prototype.hasOwnProperty.call(providers || {}, name);
}

// The groups a proxy provider's deletion would empty out, or leave dangling.
export function groupsUsingProvider(
  groups: ProxyGroup[],
  providerName: string
): ProxyGroup[] {
  return groups.filter((group) =>
    Array.isArray(group.config.use) ? group.config.use.includes(providerName) : false
  );
}

// A RULE-SET rule matches against a provider named in its payload, so a payload
// with no provider behind it is a rule that cannot run.
export function ruleSetResolves(
  providers: Record<string, RuleProvider>,
  rule: Rule
): boolean {
  if (rule.type !== 'RULE-SET') return true;
  if (!rule.payload) return true;
  return providerExists(providers, rule.payload);
}

// The rules a rule provider's deletion would leave dangling.
export function dependentsOfProvider(rules: Rule[], providerName: string): Rule[] {
  return rules.filter((r) => r.type === 'RULE-SET' && r.payload === providerName);
}

// What a proxy's or group's deletion would leave dangling.
//
// Group membership is deliberately absent: the store removes those references
// as part of the same delete, so warning about them would be describing damage
// that is not going to happen.
//
// Both kinds of provider are counted, and counted apart. They are unrelated
// sections of the config that happen to share a `proxy:` key, and "3 providers"
// would send someone looking in one of them for something sitting in the other.
export function dependentsOfOutbound(
  rules: Rule[],
  providers: Record<string, RuleProvider>,
  name: string,
  proxyProviders: Record<string, ProxyProvider> = {}
): { rules: Rule[]; providers: string[]; proxyProviders: string[] } {
  return {
    rules: rules.filter((r) => r.policy === name),
    providers: downloadingThrough(providers, name),
    proxyProviders: downloadingThrough(proxyProviders, name),
  };
}

// The providers of either kind that fetch through a given outbound.
function downloadingThrough(
  providers: Record<string, { proxy?: string }>,
  name: string
): string[] {
  return Object.entries(providers || {})
    .filter(([, provider]) => provider.proxy === name)
    .map(([providerName]) => providerName);
}

// ============= Renaming =============

// The part of the config that can name an outbound.
export interface ReferringSlice {
  proxies?: ProxyNode[];
  proxyGroups: ProxyGroup[];
  rules: Rule[];
  ruleProviders: Record<string, RuleProvider>;
  proxyProviders: Record<string, ProxyProvider>;
  ntp?: NtpConfig;
}

// Carries a rename through every exact modeled reference to the old name.
//
// Renaming without this is the same defect as deleting without cleanup, only
// quieter: the node is still there, still working, and every group, dialer
// chain, provider and rule that named it now points at nothing. Since the
// references are names and not ids, following the rename is the only way they
// can survive it.
//
// The caller is responsible for refusing a rename onto a name already in use.
// Applied anyway it would not fail — it would merge: every reference to `from`
// would silently start meaning whatever already answered to `to`, with no
// record of which was which.
//
// Collections come back by reference when nothing in them named the old value,
// so a rename with no references to fix is not an edit to everything.
export function renameOutbound(
  slice: ReferringSlice,
  from: string,
  to: string,
  options?: { excludeProxyId?: string }
): ReferringSlice {
  if (from === to || !from || !to) return slice;

  let proxiesChanged = false;
  const proxies = slice.proxies
    ? slice.proxies.map((proxy) => {
        if (options?.excludeProxyId && proxy.id === options.excludeProxyId) return proxy;
        if (proxy.config?.['dialer-proxy'] !== from) return proxy;
        proxiesChanged = true;
        return {
          ...proxy,
          config: {
            ...proxy.config,
            'dialer-proxy': to,
          },
        };
      })
    : undefined;

  let groupsChanged = false;
  const proxyGroups = slice.proxyGroups.map((group) => {
    const members = Array.isArray(group.config.proxies) ? group.config.proxies : [];
    const isMember = members.includes(from);
    const isSelected = group.config['default-selected'] === from;
    const isEmptyFallback = group.config['empty-fallback'] === from;
    const rawGroupConfig = group.config as Record<string, unknown>;
    const isGroupDialer = rawGroupConfig['dialer-proxy'] === from;
    if (!isMember && !isSelected && !isEmptyFallback && !isGroupDialer) return group;

    groupsChanged = true;
    return {
      ...group,
      config: {
        ...group.config,
        ...(isMember
          ? { proxies: members.map((member) => (member === from ? to : member)) }
          : {}),
        ...(isSelected ? { 'default-selected': to } : {}),
        ...(isEmptyFallback ? { 'empty-fallback': to } : {}),
        ...(isGroupDialer ? { 'dialer-proxy': to } : {}),
      },
    };
  });

  let rulesChanged = false;
  const rules = slice.rules.map((rule) => {
    // SUB-RULE targets a sub-rule block name rather than a proxy/group outbound.
    if (rule.type === 'SUB-RULE' || rule.policy !== from) return rule;
    rulesChanged = true;
    return { ...rule, policy: to };
  });

  let providersChanged = false;
  const ruleProviders: Record<string, RuleProvider> = {};
  Object.entries(slice.ruleProviders || {}).forEach(([name, provider]) => {
    const rawProvider = provider as unknown as Record<string, unknown>;
    const matchesProxy = provider.proxy === from;
    const matchesDialer = rawProvider['dialer-proxy'] === from;
    if (matchesProxy || matchesDialer) {
      providersChanged = true;
      ruleProviders[name] = {
        ...provider,
        ...(matchesProxy ? { proxy: to } : {}),
        ...(matchesDialer ? { 'dialer-proxy': to } : {}),
      } as RuleProvider;
    } else {
      ruleProviders[name] = provider;
    }
  });

  // A proxy provider can name an outbound in four exact places: `proxy`
  // (subscription fetch), top-level `dialer-proxy`, `override.dialer-proxy`,
  // and inline `payload[]['dialer-proxy']`.
  let proxyProvidersChanged = false;
  const proxyProviders: Record<string, ProxyProvider> = {};
  Object.entries(slice.proxyProviders || {}).forEach(([name, provider]) => {
    const rawProvider = provider as unknown as Record<string, unknown>;
    const rawOverride = provider.override as Record<string, unknown> | undefined;
    const matchesProxy = provider.proxy === from;
    const matchesTopDialer = rawProvider['dialer-proxy'] === from;
    const matchesOverrideDialer = rawOverride?.['dialer-proxy'] === from;

    let inlinePayloadChanged = false;
    const nextPayload =
      provider.type === 'inline' && Array.isArray(provider.payload)
        ? provider.payload.map((entry) => {
            if (entry && typeof entry === 'object' && (entry as Record<string, unknown>)['dialer-proxy'] === from) {
              inlinePayloadChanged = true;
              return { ...(entry as Record<string, unknown>), 'dialer-proxy': to };
            }
            return entry;
          })
        : provider.payload;

    if (matchesProxy || matchesTopDialer || matchesOverrideDialer || inlinePayloadChanged) {
      proxyProvidersChanged = true;
      proxyProviders[name] = {
        ...provider,
        ...(matchesProxy ? { proxy: to } : {}),
        ...(matchesTopDialer ? { 'dialer-proxy': to } : {}),
        ...(matchesOverrideDialer
          ? { override: { ...provider.override, 'dialer-proxy': to } as ProxyProvider['override'] }
          : {}),
        ...(inlinePayloadChanged ? { payload: nextPayload } : {}),
      } as ProxyProvider;
    } else {
      proxyProviders[name] = provider;
    }
  });

  let ntpChanged = false;
  let ntp = slice.ntp;
  if (slice.ntp && slice.ntp['dialer-proxy'] === from) {
    ntpChanged = true;
    ntp = { ...slice.ntp, 'dialer-proxy': to };
  }

  return {
    ...(slice.proxies !== undefined ? { proxies: proxiesChanged ? proxies : slice.proxies } : {}),
    proxyGroups: groupsChanged ? proxyGroups : slice.proxyGroups,
    rules: rulesChanged ? rules : slice.rules,
    ruleProviders: providersChanged ? ruleProviders : slice.ruleProviders,
    proxyProviders: proxyProvidersChanged ? proxyProviders : slice.proxyProviders,
    ...(slice.ntp !== undefined ? { ntp: ntpChanged ? ntp : slice.ntp } : {}),
  };
}

export interface AmbiguousReferenceWarning {
  kind:
    | 'group-filter'
    | 'provider-filter'
    | 'dns-proxy-fragment'
    | 'inline-rule-provider'
    | 'extension'
    | 'sub-rule-policy'
    | 'shared-old-name';
  location: string;
}

function dnsEntryMentionsProxyFragment(entry: string, name: string): boolean {
  const hashIdx = entry.indexOf('#');
  if (hashIdx === -1) return false;
  const fragment = entry.slice(hashIdx + 1);
  const proxyPart = fragment.split('&')[0];
  if (proxyPart === name) return true;
  try {
    return decodeURIComponent(proxyPart) === name;
  } catch {
    return false;
  }
}

function regexBehaviorChanges(pattern: string, from: string, to?: string): boolean {
  if (!to || !pattern) return false;
  try {
    // Mihomo regexes may begin with Go-style inline case flag `(?i)`.
    const caseInsensitive = pattern.startsWith('(?i)');
    const body = caseInsensitive ? pattern.slice(4) : pattern;
    const re = new RegExp(body, caseInsensitive ? 'i' : '');
    return re.test(from) !== re.test(to);
  } catch {
    return false;
  }
}

function extensionContainsExactToken(value: unknown, target: string, depth = 0): boolean {
  if (depth > 12 || value === null || value === undefined) return false;
  if (typeof value === 'string') {
    if (value === target) return true;
    if (dnsEntryMentionsProxyFragment(value, target)) return true;
    if (value.includes(',')) {
      return value.split(',').some((part) => part.trim() === target);
    }
    return false;
  }
  if (Array.isArray(value)) {
    return value.some((item) => extensionContainsExactToken(item, target, depth + 1));
  }
  if (typeof value === 'object') {
    return Object.values(value as Record<string, unknown>).some((v) =>
      extensionContainsExactToken(v, target, depth + 1)
    );
  }
  return false;
}

/**
 * Inspects unmodeled or regex-based config locations where renaming `from` to
 * `to` may leave ambiguous references that MUST NOT be blindly rewritten.
 */
export function findAmbiguousOutboundReferences(
  ir: Pick<MihomoIR, 'proxyGroups' | 'proxyProviders' | 'ruleProviders' | 'rules' | 'dns' | 'extensions'>,
  from: string,
  to?: string
): AmbiguousReferenceWarning[] {
  if (!from || from === to) return [];
  const warnings: AmbiguousReferenceWarning[] = [];
  const seen = new Set<string>();
  const pushUnique = (kind: AmbiguousReferenceWarning['kind'], location: string) => {
    const key = `${kind}:${location}`;
    if (seen.has(key)) return;
    seen.add(key);
    warnings.push({ kind, location });
  };

  for (const group of ir.proxyGroups || []) {
    const filter = group.config.filter;
    if (
      filter &&
      (filter.includes(from) ||
        (group.config['include-all-proxies'] && regexBehaviorChanges(filter, from, to)))
    ) {
      pushUnique('group-filter', `${group.name} (filter)`);
    }
    const excludeFilter = group.config['exclude-filter'];
    if (
      excludeFilter &&
      (excludeFilter.includes(from) ||
        (group.config['include-all-proxies'] && regexBehaviorChanges(excludeFilter, from, to)))
    ) {
      pushUnique('group-filter', `${group.name} (exclude-filter)`);
    }
  }

  for (const [providerName, provider] of Object.entries(ir.proxyProviders || {})) {
    if (provider.filter && provider.filter.includes(from)) {
      pushUnique('provider-filter', `${providerName} (filter)`);
    }
    if (provider['exclude-filter'] && provider['exclude-filter'].includes(from)) {
      pushUnique('provider-filter', `${providerName} (exclude-filter)`);
    }
  }

  const dns = ir.dns;
  if (dns) {
    const listFields: Array<keyof typeof dns> = [
      'nameserver',
      'fallback',
      'default-nameserver',
      'proxy-server-nameserver',
      'direct-nameserver',
    ];
    for (const field of listFields) {
      const entries = dns[field];
      if (Array.isArray(entries) && entries.some((e) => typeof e === 'string' && dnsEntryMentionsProxyFragment(e, from))) {
        pushUnique('dns-proxy-fragment', `dns.${String(field)}`);
      }
    }
    if (dns['nameserver-policy'] && typeof dns['nameserver-policy'] === 'object') {
      for (const [policyKey, policyVal] of Object.entries(dns['nameserver-policy'])) {
        const list = Array.isArray(policyVal) ? policyVal : [policyVal];
        if (list.some((e) => typeof e === 'string' && dnsEntryMentionsProxyFragment(e, from))) {
          pushUnique('dns-proxy-fragment', `dns.nameserver-policy.${policyKey}`);
        }
      }
    }
  }

  for (const rule of ir.rules || []) {
    if (rule.type === 'SUB-RULE' && rule.policy === from) {
      pushUnique('sub-rule-policy', `SUB-RULE (${rule.payload || rule.policy})`);
    }
  }

  for (const [providerName, provider] of Object.entries(ir.ruleProviders || {})) {
    if (provider.type === 'inline' && Array.isArray(provider.payload)) {
      const mentions = provider.payload.some(
        (line) =>
          typeof line === 'string' &&
          line.split(',').some((part) => part.trim() === from)
      );
      if (mentions) {
        pushUnique('inline-rule-provider', `rule-providers.${providerName}`);
      }
    }
  }

  if (ir.extensions && typeof ir.extensions === 'object') {
    for (const [extKey, extVal] of Object.entries(ir.extensions)) {
      if (extensionContainsExactToken(extVal, from)) {
        pushUnique('extension', `extensions.${extKey}`);
      }
    }
  }

  return warnings;
}

// ============= Validation =============

// One thing wrong with the config, as an i18n key and its interpolations.
//
// A key rather than a sentence because this is produced in a store, which has
// no `t`. The component that shows it translates.
export interface ConfigProblem {
  key: string;
  params?: Record<string, string>;
}

// Everything that would stop mihomo starting, or start it in a state nobody
// asked for.
//
// This is what stands between a half-finished edit and a subscription URL. A
// saved config is not a draft: it is fetched by a client that will either run
// it or fail to, with no editor open to explain why. So the editor refuses to
// publish one it can already tell is broken.
//
// Deliberately not listed: a `default-selected` that names a non-member.
// mihomo documents falling back to the first member, so the config runs — the
// form marks it, but it is not a reason to block a save.
export function validateIR(ir: {
  proxies: ProxyNode[];
  proxyGroups: ProxyGroup[];
  rules: Rule[];
  ruleProviders: Record<string, RuleProvider>;
  proxyProviders?: Record<string, ProxyProvider>;
}): ConfigProblem[] {
  const problems: ConfigProblem[] = [];
  const { proxies, proxyGroups, rules, ruleProviders } = ir;
  const proxyProviders = ir.proxyProviders || {};

  // Duplicate names. mihomo refuses a config with two outbounds answering to
  // the same name, and it is the one problem the editor cannot flag in place:
  // both entries look perfectly correct on their own. A reserved name is the
  // same fault with the other half off-screen — the entry it collides with is
  // one mihomo supplied rather than one in the file.
  const seen = new Set<string>();
  const reported = new Set<string>();
  [...proxies, ...proxyGroups].forEach(({ name }) => {
    if (!name || reported.has(name)) return;
    if (isReservedName(name)) {
      reported.add(name);
      problems.push({ key: 'validation.reservedName', params: { name } });
      return;
    }
    if (seen.has(name)) {
      reported.add(name);
      problems.push({ key: 'validation.duplicateName', params: { name } });
    }
    seen.add(name);
  });

  proxyGroups.forEach((group) => {
    const members = Array.isArray(group.config.proxies) ? group.config.proxies : [];
    const used = Array.isArray(group.config.use) ? group.config.use : [];
    // A group with nothing to choose between is rejected by mihomo outright.
    // Pulling in a provider counts: a subscription-backed group is normally
    // nothing but `use:`, and its members are not known until mihomo fetches
    // them.
    if (members.length === 0 && used.length === 0) {
      problems.push({ key: 'validation.emptyGroup', params: { group: group.name } });
      return;
    }
    members.forEach((member) => {
      if (!outboundResolves(proxies, proxyGroups, member)) {
        problems.push({
          key: 'validation.groupMember',
          params: { group: group.name, name: member },
        });
      }
    });
    used.forEach((providerName) => {
      if (!proxyProviderExists(proxyProviders, providerName)) {
        problems.push({
          key: 'validation.groupProvider',
          params: { group: group.name, name: providerName },
        });
      }
    });
  });

  rules.forEach((rule) => {
    if (!policyResolves(proxies, proxyGroups, rule.policy)) {
      problems.push({
        key: 'validation.rulePolicy',
        params: { policy: rule.policy, rule: rule.payload || rule.type },
      });
    }
    if (!ruleSetResolves(ruleProviders, rule)) {
      problems.push({ key: 'validation.ruleProvider', params: { name: rule.payload } });
    }
  });

  Object.entries(ruleProviders || {}).forEach(([providerName, provider]) => {
    const via = provider.proxy;
    if (via && via !== 'DIRECT' && !nameResolvesIn(proxies, proxyGroups, via)) {
      problems.push({
        key: 'validation.providerProxy',
        params: { provider: providerName, name: via },
      });
    }
  });

  // Same check on the other kind of provider. DIRECT is the one built-in worth
  // allowing here: a subscription fetched through REJECT is not a subscription.
  Object.entries(proxyProviders).forEach(([providerName, provider]) => {
    const via = provider.proxy;
    if (via && via !== 'DIRECT' && !nameResolvesIn(proxies, proxyGroups, via)) {
      problems.push({
        key: 'validation.proxyProviderProxy',
        params: { provider: providerName, name: via },
      });
    }
  });

  return problems;
}
