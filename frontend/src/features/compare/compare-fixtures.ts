import type { ComparisonResult } from "@/services/backend";
import type { ComparisonSide } from "./comparison-model";

/** Scenario 01, by key: the buggy result lacks 3 employees; one name differs (to show a change). */
export const left: ComparisonSide = {
  tabId: "t1",
  title: "Buggy",
  truncated: false,
  columns: [
    { name: "EmployeeID", type: "INT", nullable: false },
    { name: "Name", type: "NVARCHAR", nullable: false },
    { name: "Department", type: "NVARCHAR", nullable: true },
  ],
  rows: [
    [1, "Amal", "Sales"],
    [2, "Nimal", "IT"],
  ],
};

export const right: ComparisonSide = {
  tabId: "t2",
  title: "Correct",
  truncated: false,
  columns: [
    { name: "EmployeeID", type: "INT", nullable: false },
    { name: "Name", type: "NVARCHAR", nullable: false },
    { name: "Department", type: "NVARCHAR", nullable: true },
  ],
  rows: [
    [1, "Amal", "Sales"],
    [2, "Nimal", "Finance"],
    [3, "Kamal", "(no department)"],
  ],
};

const columns = [
  { left: "EmployeeID", right: "EmployeeID", kind: "exact", key: true },
  { left: "Name", right: "Name", kind: "string", key: false },
  { left: "Department", right: "Department", kind: "string", key: false },
];

export const keyResult = {
  mode: "key",
  equal: false,
  complete: true,
  incomplete: [],
  columns,
  onlyLeft: [],
  onlyRight: [],
  summary: { leftRows: 2, rightRows: 3, same: 1, added: 1, removed: 0, changed: 1, duplicateKeys: 0 },
  rows: [],
  duplicateKeys: [],
  notes: ["Strings compare exactly (case, accents and trailing spaces count); the database's collation is not applied."],
  aligned: [
    { kind: "same", left: 0, right: 0 },
    { kind: "changed", left: 1, right: 1, changed: [2] },
    { kind: "added", left: -1, right: 2 },
  ],
} as unknown as ComparisonResult;

/** Full rows: the left has one row three times, the right once. */
export const multiLeft: ComparisonSide = {
  tabId: "t1",
  title: "Left",
  truncated: true,
  columns: [{ name: "City", type: "NVARCHAR", nullable: true }],
  rows: [["Kandy"], ["Kandy"], ["Kandy"], ["Galle"]],
};

export const multiRight: ComparisonSide = {
  tabId: "t2",
  title: "Right",
  truncated: false,
  columns: [{ name: "City", type: "NVARCHAR", nullable: true }],
  rows: [["Galle"], ["Kandy"]],
};

export const multisetResult = {
  mode: "multiset",
  equal: false,
  complete: false,
  incomplete: ["The left result was truncated by a row or size limit: rows beyond it were not compared."],
  columns: [{ left: "City", right: "City", kind: "string", key: false }],
  onlyLeft: [],
  onlyRight: [],
  summary: { leftRows: 4, rightRows: 2, same: 2, added: 0, removed: 2, changed: 0, duplicateKeys: 0 },
  rows: [],
  duplicateKeys: [],
  notes: [],
  aligned: [
    { kind: "same", left: 3, right: 0 },
    { kind: "same", left: 0, right: 1, leftCount: 3, rightCount: 1 },
    { kind: "removed", left: 1, right: -1, leftCount: 3, rightCount: 1 },
    { kind: "removed", left: 2, right: -1, leftCount: 3, rightCount: 1 },
  ],
} as unknown as ComparisonResult;
