import type { ProjectDetail } from "../api.gen";

// Keep each recommendation alongside the workflow it describes. Guidance
// never records a staff score or changes a project or issue.
const guidance = new Map([
  [
    "Clients",
    "Search before creating a client. Check the billing address and primary contact. Reuse the same client for additional jobs.",
  ],
  [
    "Leads",
    "Record the inquiry and next follow-up. When converting a qualified lead, check for an existing client and choose a direct job or a proposal.",
  ],
  [
    "Job archive",
    "Check that tasks and visits are closed, invoices have no drafts and the balance is clear. Restoring a job requires a reason and preserves its terminal stage.",
  ],
  [
    "Jobs",
    "Search by number, client or site. Direct jobs start in research. To find proposed work, search its P- number. Completing a task leaves the job stage unchanged.",
  ],
  [
    "Proposals",
    "Confirm the current sent revision and the office-local validity date. Use ready proposal evidence from the same job. Acceptance retains the digits and moves the job into research.",
  ],
  [
    "Documents",
    "Check the project, document category and version. Wait for the scan to finish before using a file. Report a rejected file by describing the problem without attaching a copy.",
  ],
  [
    "Schedule",
    "Check the office time zone and each crew member’s availability. For a repeated hour, verify the offset. A scheduled visit does not create a time entry.",
  ],
  [
    "Time",
    "Record the actual start and either elapsed minutes or the finish time. For a correction, choose the original entry and give the reason. Only the replacement counts toward totals.",
  ],
  [
    "Billing",
    "Check the invoice number and outstanding balance before entering a receipt. Use its original reference. If a payment was recorded in error, reverse it with a reason.",
  ],
  [
    "Research",
    "Check each applicable item against its source and checker. Review parcel and adjoining owner references, recording identifiers, units and datum. Resolve missing references before relying on the results.",
  ],
  [
    "Support",
    "Describe one problem at a time. Use fictional data for reproduction steps. Coordinators assign an eligible owner, start work, explain the resolution and then close the report.",
  ],
]);

export const modules = Array.from(guidance.keys());

export function Training({ module, project }: { module?: string; project?: ProjectDetail }) {
  const name = module?.trim().toLowerCase();
  const subject =
    name === "production" || name === "survey production"
      ? "Research"
      : (modules.find((key) => key.toLowerCase() === name) ?? "Support");
  const readiness = project?.production?.readiness;
  return (
    <details className="training">
      <summary>{module ? subject + " guidance" : "Workflow guidance"}</summary>
      <dl>
        {Array.from(guidance, ([name, body]) =>
          !module || name === subject ? (
            <div key={name}>
              <dt>{name}</dt>
              <dd>{body}</dd>
            </div>
          ) : null,
        )}
      </dl>
      {(!module || subject === "Research") && (
        <>
          {project?.production && (
            <p>
              Research readiness for this job ·{" "}
              {readiness === undefined ? "Unavailable" : readiness + "%"}
            </p>
          )}
          <p>
            Check readiness in the job’s production records. Only complete items count toward the
            percentage. Exclude inapplicable items. When none apply, readiness is unavailable.
            Project progress does not establish professional approval or individual proficiency.
          </p>
        </>
      )}
    </details>
  );
}
