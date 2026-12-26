import { BrandMark } from '@/components/Icon';
import { GitHubMark } from '@/components/GitHubMark';
import { ErrorNotice } from '@/components/legacy';
import { Button } from '@/components/ui/button';

const problems: Record<string, string> = {
  cancelled: 'The sign-in was cancelled on GitHub.',
  expired: 'The sign-in took too long or was started in another browser. Try again.',
  failed: 'GitHub did not confirm the sign-in. Try again.',
};

/** Decoration only: height, colour and width of each house. */
const houses: [number, string, number][] = [
  [90, '#6fd6ae', 74], [150, '#7cc4ff', 66], [118, '#ffd35c', 84], [220, '#ff9d80', 78], [172, '#6fd6ae', 70], [250, '#7cc4ff', 88], [140, '#ff3d6e', 72],
  [205, '#ffd35c', 80], [110, '#6fd6ae', 90], [185, '#ff9d80', 70], [130, '#7cc4ff', 82], [228, '#6fd6ae', 76], [160, '#ffd35c', 70], [98, '#ff9d80', 86],
];

export function SignInPage() {
  const problem = problems[new URLSearchParams(window.location.search).get('sign_in') ?? ''];
  return (
    <main className="city-sky relative flex min-h-dvh flex-col overflow-hidden">
      <div className="city-clouds high" aria-hidden><i /><i /><i /></div>
      <div className="relative mx-auto flex w-full max-w-xl flex-1 flex-col items-center justify-center px-5 py-12 text-center">
        <BrandMark size={64} />
        <h1 className="mt-6 text-[clamp(38px,7vw,60px)] leading-[1.04] font-extrabold tracking-[-0.04em] text-balance">See your codebase like a city</h1>
        <p className="mt-4 max-w-md text-[17px]">RepoMind shows what your code uses and what a change can reach, with evidence for every link.</p>
        {problem && <div className="mt-6 w-full text-left"><ErrorNotice message={problem} /></div>}
        <Button asChild size="lg" className="mt-8 h-14 bg-foreground px-8 text-[17px] hover:bg-foreground/90">
          <a href="/api/v1/auth/github/login"><GitHubMark /> Continue with GitHub</a>
        </Button>
        <p className="mt-5 max-w-sm text-sm">RepoMind can only read. You choose the repositories, and it never changes or runs your code.</p>
      </div>
      <div className="relative flex h-[clamp(130px,30vh,270px)] items-end justify-center gap-1.5" aria-hidden>
        {houses.map(([height, colour, width], i) => (
          <span key={i} className="skyline-house sign-in-house shrink-0 rounded-t-md" style={{ height: `${height / 2.7}%`, width, backgroundColor: colour, animationDelay: `${i * 45}ms` }} />
        ))}
      </div>
    </main>
  );
}
