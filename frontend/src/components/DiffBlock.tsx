export default function DiffBlock({ diff }: { diff: string }) {
  const lines = (diff || '(no diff)').split('\n')
  return (
    <pre className="diff" aria-label="Diff">
      {lines.map((line, i) => (
        <div
          key={i}
          className={
            line.startsWith('+') && !line.startsWith('+++')
              ? 'diff-add'
              : line.startsWith('-') && !line.startsWith('---')
                ? 'diff-del'
                : undefined
          }
        >
          {line || ' '}
        </div>
      ))}
    </pre>
  )
}
