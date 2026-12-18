import { useState } from "react";
import type { Job } from "../api.gen";
import { Editor, field } from "./shared";

const transitions: Record<string, string[]> = {
  quote: [],
  research: ["field", "drafting"],
  field: ["drafting"],
  drafting: ["review"],
  review: ["delivered", "drafting"],
  delivered: ["complete"],
};

function reasonLabel(from: string, to: string) {
  if (to === "cancelled") return "Cancellation reason";
  if (to === "drafting" && from === "review") return "Rework reason";
  if (to === "drafting" && from === "research") return "Reason to skip field work";
}

function stageLabel(from: string, to: string) {
  if (from === "review") {
    if (to === "delivered") return "Approve review and deliver";
    if (to === "drafting") return "Return to drafting for rework";
  }
  if (from === "research" && to === "drafting") return "Drafting (office only)";
  return to === "cancelled" ? "Cancel project" : "Move to " + to;
}

export function StageChange({ job }: { job: Job }) {
  const [from, setFrom] = useState("");
  const [stage, setStage] = useState("");
  const close = () => {
    setFrom("");
    setStage("");
  };
  const options = transitions[from || job.stage];
  if (!options || (job.held && job.stage === "delivered")) return null;
  if (!from)
    return (
      <button
        className="button"
        onClick={() => {
          setFrom(job.stage);
          if (job.held) setStage("cancelled");
        }}
      >
        {job.held ? "Cancel project" : "Change stage"}
      </button>
    );

  const reason = reasonLabel(from, stage);
  const closing = stage === "complete" || stage === "cancelled";
  const resolve = job.held ? "Cancel" : "Complete or cancel";
  return (
    <Editor
      parent={job}
      action="project.stage"
      label="Save stage"
      cancel={close}
      done={close}
      blocked={
        from !== job.stage
          ? "The project stage changed. Close this form and review the current stage."
          : closing && job.openTasks > 0
            ? `${resolve} all open tasks first.`
            : closing && (job.openVisits ?? 0) > 0
              ? `${resolve} all open visits first.`
              : undefined
      }
      input={(form) => ({
        stage,
        reason: reason ? field(form, "reason") : undefined,
        outcome:
          from === "review" && stage !== "cancelled"
            ? stage === "delivered"
              ? "approved"
              : "rework"
            : undefined,
      })}
    >
      {!job.held && (
        <label className="field">
          Next stage
          <select required value={stage} onChange={(event) => setStage(event.target.value)}>
            <option value="" disabled>
              Choose an action
            </option>
            {options.map((option) => (
              <option key={option} value={option}>
                {stageLabel(from, option)}
              </option>
            ))}
            {from !== "delivered" && <option value="cancelled">Cancel project</option>}
          </select>
        </label>
      )}
      {reason && (
        <label key={reason} className="field">
          {reason}
          <textarea name="reason" required />
        </label>
      )}
      {stage === "cancelled" && <p>This cancels the project and supersedes any open proposal.</p>}
    </Editor>
  );
}
