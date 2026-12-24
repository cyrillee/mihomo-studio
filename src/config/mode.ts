// Independent NAS/local deployment mode.
// When built with VITE_LOCAL_MODE=true, the app hides GitHub OAuth sign-in,
// cloud library/subscription sharing, and server-side third-party URL fetching,
// keeping browser local drafts plus same-origin password protection and real
// `mihomo -t` kernel validation.
export const IS_LOCAL_MODE = import.meta.env.VITE_LOCAL_MODE === 'true';
