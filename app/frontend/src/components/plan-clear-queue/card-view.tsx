import type { BlockerCard, BlockerType, PlanIssue } from "@/api/client";
import { INPUT_COARSE, INPUT_FOCUS } from "@/components/controls";
import { Markdown } from "./markdown";
import { selectedOption, type Draft } from "./sweep";

export const TYPE_LABELS: Record<BlockerType, string> = {
  decision: "Decision",
  gate: "Gate",
  stuck_agent: "Stuck agent",
  upstream_drift: "Upstream drift",
  canceled_edge: "Canceled dependency",
  scope_exception: "Scope exception",
};

const PILL =
  "flex min-h-[28px] coarse:min-h-[36px] cursor-pointer items-center gap-2 rounded border px-2 py-1 has-[:focus-visible]:outline has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent";

function Pill({ name, checked, onSelect, label, detail, hint }: {
  name: string;
  checked: boolean;
  onSelect: () => void;
  label: string;
  detail?: string;
  hint?: string;
}) {
  return (
    <label className={`${PILL} ${checked ? "border-accent-green text-text-primary" : "border-border text-text-secondary"}`}>
      <input type="radio" className="sr-only" name={name} checked={checked} onChange={onSelect} />
      {hint && (
        <kbd aria-hidden="true" className="text-text-secondary">
          {hint}
        </kbd>
      )}
      <span className="min-w-0 flex-1">
        <span className="block break-words">{label}</span>
        {detail && <span className="block break-words text-text-secondary">{detail}</span>}
      </span>
    </label>
  );
}

function Answer({ card, draft, onChoose, onText }: {
  card: BlockerCard;
  draft: Draft | undefined;
  onChoose: (option: string | null) => void;
  onText: (text: string) => void;
}) {
  const selected = selectedOption(card, draft);
  const textLabel = selected ? `Note on “${selected.label}” (optional)` : "Your answer";
  return (
    <div className="flex flex-col gap-2">
      {card.options.length > 0 && (
        <div role="radiogroup" aria-label="Options" className="flex flex-col gap-1">
          {card.options.map((option, i) => (
            <Pill
              key={option.label}
              name={`option-${card.key}`}
              checked={selected?.label === option.label}
              onSelect={() => onChoose(option.label)}
              label={option.recommended ? `${option.label} (recommended)` : option.label}
              detail={option.detail}
              hint={i < 9 ? String(i + 1) : undefined}
            />
          ))}
          <Pill name={`option-${card.key}`} checked={!selected} onSelect={() => onChoose(null)} label="Custom answer" />
        </div>
      )}
      <label className="flex flex-col gap-1 text-text-secondary">
        {textLabel}
        <textarea
          rows={3}
          value={draft?.text ?? ""}
          onChange={(e) => onText(e.target.value)}
          className={`w-full resize-y rounded border border-border bg-bg-inset px-2 py-1 text-text-primary ${INPUT_COARSE} ${INPUT_FOCUS}`}
        />
      </label>
    </div>
  );
}

const LINK = "inline-flex min-h-[28px] coarse:min-h-[36px] items-center text-accent underline";

export function CardView({ card, draft, issue, onChoose, onText, onOpenTab }: {
  card: BlockerCard;
  draft: Draft | undefined;
  /** The card's issue, for its PR and live tab. */
  issue: PlanIssue | undefined;
  onChoose: (option: string | null) => void;
  onText: (text: string) => void;
  onOpenTab: (server: string, windowId: string) => void;
}) {
  const tab = issue?.tabs[0];
  return (
    <article aria-label={`${card.key} ${card.title}`} className="flex flex-col gap-3">
      <div>
        <div className="text-text-secondary">
          {TYPE_LABELS[card.type]} · Unlocks {card.unlock_count}
        </div>
        <h3 className="break-words text-sm text-text-primary">
          {card.key} {card.title}
        </h3>
      </div>
      {card.type !== "decision" && card.type !== "gate" && card.reason && (
        <p className="break-words text-signal-yellow">{card.reason}</p>
      )}
      {card.explanation && (card.explanation.why || card.explanation.next_to_run) && (
        <div
          data-testid="card-explanation"
          className="flex flex-col gap-0.5 rounded border border-border bg-bg-inset px-2 py-1.5 text-text-secondary"
        >
          {card.explanation.why && (
            <p className="break-words">
              <span className="text-text-primary">Why:</span> {card.explanation.why}
            </p>
          )}
          {card.explanation.next_to_run && (
            <p className="break-words">
              <span className="text-text-primary">Next:</span> {card.explanation.next_to_run}
            </p>
          )}
        </div>
      )}
      {card.question !== card.title && <Markdown source={card.question} />}
      {card.upstream.map((upstream) => (
        <details key={upstream.key} className="rounded border border-border px-2 py-1">
          <summary className="cursor-pointer py-1 text-text-secondary">
            {upstream.key} result · {upstream.title}
          </summary>
          <Markdown source={upstream.result} />
        </details>
      ))}
      <div className="flex flex-wrap gap-x-3">
        <a className={LINK} href={card.url} target="_blank" rel="noopener noreferrer">
          Linear issue
        </a>
        {issue?.pr && (
          <a className={LINK} href={issue.pr.url} target="_blank" rel="noopener noreferrer">
            PR #{issue.pr.number}
          </a>
        )}
        {tab && (
          <button type="button" className={LINK} onClick={() => onOpenTab(tab.server, tab.window_id)}>
            Live tab
          </button>
        )}
      </div>
      {card.actions.includes("answer") && <Answer card={card} draft={draft} onChoose={onChoose} onText={onText} />}
    </article>
  );
}
