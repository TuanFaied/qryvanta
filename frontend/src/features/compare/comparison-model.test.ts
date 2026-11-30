import { describe, expect, it } from "vitest";
import { keyResult, left, multiLeft, multiRight, multisetResult, right } from "./compare-fixtures";
import { columnIndexes, countLabel, differencesTsv, rowValues, visibleRows } from "./comparison-model";

describe("comparison model", () => {
  it("shows every aligned row, or only the differences", () => {
    expect(visibleRows(keyResult, false)).toHaveLength(3);
    expect(visibleRows(keyResult, true).map((a) => a.kind)).toEqual(["changed", "added"]);
  });

  it("finds compared columns in each side, by name and through a mapping", () => {
    expect(columnIndexes(keyResult, left, "left")).toEqual([0, 1, 2]);
    const renamed = { ...right, columns: [right.columns[2]!, right.columns[0]!, { ...right.columns[1]!, name: "FullName" }] };
    const mapped = { ...keyResult, columns: [...keyResult.columns!.slice(0, 1), { ...keyResult.columns![1]!, right: "FullName" }] };
    expect(columnIndexes(mapped, renamed, "right")).toEqual([1, 2]);
    expect(rowValues(2, right, [0, 1, 2])).toEqual([3, "Kamal", "(no department)"]);
    expect(rowValues(-1, right, [0])).toBeNull();
  });

  it("labels duplicate counts in multiset mode", () => {
    expect(countLabel(multisetResult.aligned![1]!)).toBe("3× left, 1× right");
    expect(countLabel(multisetResult.aligned![0]!)).toBeNull();
  });

  it("copies the differences as TSV, both sides of a change", () => {
    expect(differencesTsv(keyResult, left, right)).toBe(
      "Change\tSide\tEmployeeID\tName\tDepartment\tCount\n" +
        "Changed\tleft\t2\tNimal\tIT\t\n" +
        "Changed\tright\t2\tNimal\tFinance\t\n" +
        "Added\tright\t3\tKamal\t(no department)\t\n",
    );
    expect(differencesTsv(multisetResult, multiLeft, multiRight)).toBe(
      "Change\tSide\tCity\tCount\nRemoved\tleft\tKandy\t3× left, 1× right\nRemoved\tleft\tKandy\t3× left, 1× right\n",
    );
  });
});
