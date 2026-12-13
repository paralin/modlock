/**
 * Flow draws a short chain of steps, such as a chat command, the call that
 * handles it and what the player sees, as chips joined by arrows. It wraps on
 * narrow screens and reads as an ordered list; the arrows are decoration.
 */
export function Flow({
  steps,
  label,
  className,
}: {
  steps: readonly string[]
  label?: string
  className?: string
}) {
  return (
    <ol
      className={className ? `flow not-prose ${className}` : 'flow not-prose'}
      aria-label={label}
    >
      {steps.map((step, index) => (
        <li key={index}>{step}</li>
      ))}
    </ol>
  )
}
