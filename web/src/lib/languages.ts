const names: Record<string, string> = {
  go: 'Go', python: 'Python', javascript: 'JavaScript', typescript: 'TypeScript', java: 'Java', c: 'C', cpp: 'C++', rust: 'Rust',
};

export const languageName = (id: string) => names[id] ?? id;

/** "Go, Python and Java" */
export const languageList = (ids: string[]) => new Intl.ListFormat('en', { type: 'conjunction', style: 'long' }).format(ids.map(languageName)).replace(', and ', ' and ');
