import { useId } from "react";
import { Check } from "lucide-react";
import type { Copy } from "../i18n";
export type ApprovalInputValues = Record<
  string,
  Record<string, string | number>
>;
export type ApprovalInputField = {
  name: string;
  label: string;
  type: "text" | "number" | "select" | "date_or_none";
  required: boolean;
  options?: Array<{
    value: string;
    label: string;
  }>;
  min?: number;
  max?: number;
  max_length?: number;
};
export type ApprovalInputForm = {
  schema_version: number;
  submit_label?: string;
  entries: Array<{
    id: string;
    label: string;
    summary: string;
    fields: ApprovalInputField[] | null;
  }>;
};
export function supportedApprovalForm(form: ApprovalInputForm) {
  if (
    form?.schema_version !== 1 ||
    !Array.isArray(form.entries) ||
    form.entries.length < 1 ||
    form.entries.length > 20
  )
    return false;
  if (
    form.submit_label !== undefined &&
    form.submit_label !== "" &&
    (typeof form.submit_label !== "string" ||
      !form.submit_label.trim() ||
      [...form.submit_label].length > 80 ||
      /[\p{Cc}\p{Cs}\u2028\u2029]/u.test(form.submit_label))
  )
    return false;
  const seen = new Set<string>();
  return form.entries.every((entry) => {
    if (
      !entry ||
      typeof entry.id !== "string" ||
      !entry.id ||
      seen.has(entry.id) ||
      typeof entry.label !== "string" ||
      typeof entry.summary !== "string" ||
      (entry.fields !== null &&
        (!Array.isArray(entry.fields) || entry.fields.length > 20))
    )
      return false;
    seen.add(entry.id);
    const fields = new Set<string>();
    return (entry.fields ?? []).every((field) => {
      if (
        !field ||
        typeof field.name !== "string" ||
        !field.name ||
        fields.has(field.name) ||
        typeof field.label !== "string" ||
        !["text", "number", "select", "date_or_none"].includes(field.type) ||
        typeof field.required !== "boolean"
      )
        return false;
      fields.add(field.name);
      return (
        field.type !== "select" ||
        (Array.isArray(field.options) &&
          field.options.length > 0 &&
          field.options.length <= 2000 &&
          field.options.every(
            (option) =>
              typeof option.value === "string" &&
              typeof option.label === "string",
          ))
      );
    });
  });
}
export function approvalFieldValid(field: ApprovalInputField, value: unknown) {
  if (value === undefined || value === "") return !field.required;
  if (field.type === "number")
    return (
      typeof value === "number" &&
      Number.isFinite(value) &&
      Math.abs(value * 100 - Math.round(value * 100)) < 1e-7 &&
      (field.min === undefined || value >= field.min) &&
      (field.max === undefined || value <= field.max)
    );
  if (
    typeof value !== "string" ||
    value.length > (field.max_length ?? 500) ||
    /[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/u.test(value)
  )
    return false;
  if (field.type === "select")
    return field.options?.some((option) => option.value === value) ?? false;
  if (field.type === "date_or_none")
    return (
      value === "no_expiry" ||
      (/^\d{4}-\d{2}-\d{2}$/u.test(value) &&
        !Number.isNaN(Date.parse(value)) &&
        new Date(value).toISOString().slice(0, 10) === value)
    );
  return !field.required || value.trim().length > 0;
}
export function approvalFormValid(
  form: ApprovalInputForm,
  values: ApprovalInputValues,
) {
  return (
    supportedApprovalForm(form) &&
    form.entries.every((entry) =>
      (entry.fields ?? []).every((field) =>
        approvalFieldValid(field, values[entry.id]?.[field.name]),
      ),
    )
  );
}
// Up to this many options are shown as rows to tap; longer lists keep the menu.
const ROW_OPTIONS = 6;
const asRows = (field: ApprovalInputField) =>
  field.type === "select" && (field.options?.length ?? 0) <= ROW_OPTIONS;
export function singleChoiceForm(form?: ApprovalInputForm) {
  const fields = form?.entries?.flatMap((entry) => entry.fields ?? []) ?? [];
  return fields.length === 1 && asRows(fields[0]);
}
export function ApprovalFields({
  form,
  values,
  onChange,
  disabled,
  text,
  title,
  numbered,
  onPick,
}: {
  form: ApprovalInputForm;
  values: ApprovalInputValues;
  onChange: (values: ApprovalInputValues) => void;
  disabled: boolean;
  text: Copy;
  title: string;
  numbered: boolean;
  // A question sends its answer as soon as a row is clicked; arrow keys only move the choice.
  onPick?: (values: ApprovalInputValues) => void;
}) {
  const copy = text.approval.composer;
  const group = useId();
  const change = (id: string, field: string, value: string | number) =>
    onChange({ ...values, [id]: { ...values[id], [field]: value } });
  return (
    <div className="approvalInputForm">
      {form.entries.map((entry) => (
        <fieldset key={entry.id} disabled={disabled}>
          {/* One entry that only repeats the card's title needs no second heading. */}
          <legend
            className={
              form.entries.length === 1 && entry.label.trim() === title.trim()
                ? "srOnly"
                : undefined
            }
          >
            {entry.label}
          </legend>
          {entry.summary && <p>{entry.summary}</p>}
          {(entry.fields ?? []).map((field) => {
            const value = values[entry.id]?.[field.name];
            const invalid =
              value !== undefined && !approvalFieldValid(field, value);
            const shared = {
              "aria-invalid": invalid,
              required: field.required,
            };
            const label = (
              <span className={numbered ? "srOnly" : "approvalInputLabel"}>
                {field.label}
                {!field.required && <small>{copy.optional}</small>}
              </span>
            );
            if (asRows(field))
              return (
                <div
                  className="approvalChoices"
                  key={field.name}
                  role="radiogroup"
                  aria-label={field.label}
                  aria-required={field.required}
                >
                  {label}
                  {field.options?.map((option, index) => (
                    <label className="approvalChoice" key={option.value}>
                      <input
                        type="radio"
                        name={`${group}-${entry.id}-${field.name}`}
                        value={option.value}
                        checked={value === option.value}
                        onChange={() =>
                          change(entry.id, field.name, option.value)
                        }
                        // An optional answer can be taken back by picking it again.
                        onClick={(event) => {
                          if (onPick && event.detail > 0)
                            onPick({ ...values, [entry.id]: { ...values[entry.id], [field.name]: option.value } });
                          else if (!field.required && value === option.value)
                            change(entry.id, field.name, "");
                        }}
                      />
                      <span className="approvalChoiceMark" aria-hidden="true">
                        {numbered ? index + 1 : null}
                      </span>
                      <span>{option.label}</span>
                      <Check size={16} aria-hidden="true" />
                    </label>
                  ))}
                </div>
              );
            return (
              <div className="approvalInputField" key={field.name}>
                <label>
                  {label}
                  {field.type === "select" ? (
                    <select
                      {...shared}
                      value={value ?? ""}
                      onChange={(event) =>
                        change(entry.id, field.name, event.target.value)
                      }
                    >
                      <option value="">{copy.chooseValue}</option>
                      {field.options?.map((option) => (
                        <option key={option.value} value={option.value}>
                          {option.label}
                        </option>
                      ))}
                    </select>
                  ) : field.type === "date_or_none" ? (
                    <input
                      {...shared}
                      type="date"
                      disabled={disabled || value === "no_expiry"}
                      value={value === "no_expiry" ? "" : (value ?? "")}
                      onChange={(event) =>
                        change(entry.id, field.name, event.target.value)
                      }
                    />
                  ) : (
                    <input
                      {...shared}
                      type={field.type === "number" ? "number" : "text"}
                      value={value ?? ""}
                      min={field.min}
                      max={field.max}
                      step={field.type === "number" ? "0.01" : undefined}
                      maxLength={field.max_length ?? 500}
                      onChange={(event) =>
                        change(
                          entry.id,
                          field.name,
                          field.type === "number" && event.target.value !== ""
                            ? Number(event.target.value)
                            : event.target.value,
                        )
                      }
                    />
                  )}
                </label>
                {field.type === "date_or_none" && (
                  <label className="approvalInputNone">
                    <input
                      type="checkbox"
                      checked={value === "no_expiry"}
                      onChange={(event) =>
                        change(
                          entry.id,
                          field.name,
                          event.target.checked ? "no_expiry" : "",
                        )
                      }
                    />
                    {copy.noExpiry}
                  </label>
                )}
                {invalid && (
                  <p className="compactError" role="alert">
                    {copy.invalidField}
                  </p>
                )}
              </div>
            );
          })}
        </fieldset>
      ))}
    </div>
  );
}
