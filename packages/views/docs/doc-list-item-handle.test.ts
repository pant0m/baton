import { decode, encode, extensions } from "@baton/editor";
import { Editor } from "@tiptap/core";
import { afterEach, expect, test } from "vitest";
import {
  convertListItemType,
  deleteListItem,
  duplicateListItem,
  moveListItem,
  resolveListItemFromElement,
} from "./doc-list-item-handle";

const editors: Editor[] = [];

function createEditor(markdown: string): Editor {
  const element = document.createElement("div");
  document.body.append(element);
  const editor = new Editor({
    element,
    extensions,
    content: "",
    injectCSS: false,
  });
  editor.commands.setContent(decode(markdown, editor.schema), { emitUpdate: false });
  editors.push(editor);
  return editor;
}

afterEach(() => {
  while (editors.length) {
    const ed = editors.pop()!;
    const el = ed.options.element;
    ed.destroy();
    if (el instanceof HTMLElement) el.remove();
  }
});

test("moveListItem reorders sibling bullet items, task items, and nested list items within their own list", () => {
  const ed = createEditor("- First\n- Second\n- Third");
  const texts = (editor: Editor) =>
    Array.from({ length: editor.state.doc.firstChild!.childCount }, (_, i) =>
      editor.state.doc.firstChild!.child(i).textContent,
    );
  // Move First (0) to end (gap 3)
  expect(moveListItem(ed, 0, 0, 3)).toBe(true);
  expect(texts(ed)).toEqual(["Second", "Third", "First"]);
  const roundTripped = decode(encode(ed.state.doc), ed.schema);
  expect(Array.from({ length: roundTripped.firstChild!.childCount }, (_, i) => roundTripped.firstChild!.child(i).textContent)).toEqual([
    "Second",
    "Third",
    "First",
  ]);
  // Move First (2) back to start (gap 0)
  expect(moveListItem(ed, 0, 2, 0)).toBe(true);
  expect(texts(ed)).toEqual(["First", "Second", "Third"]);
  // No-op moves return false
  expect(moveListItem(ed, 0, 1, 1)).toBe(false);
  expect(moveListItem(ed, 0, 1, 2)).toBe(false);

  // Task list preserves checked state across reorder
  const taskEd = createEditor("- [x] Done task\n- [ ] Open task\n- [ ] Later task");
  expect(moveListItem(taskEd, 0, 2, 0)).toBe(true);
  const firstTask = taskEd.state.doc.firstChild!.child(0);
  const secondTask = taskEd.state.doc.firstChild!.child(1);
  expect(firstTask.textContent).toBe("Later task");
  expect(firstTask.attrs.checked).toBe(false);
  expect(secondTask.textContent).toBe("Done task");
  expect(secondTask.attrs.checked).toBe(true);

  // Nested list reorder stays within the nested list without disturbing outer siblings
  const nestedEd = createEditor("- Outer A\n  - Child 1\n  - Child 2\n- Outer B");
  let nestedListPos = -1;
  nestedEd.state.doc.descendants((node, pos) => {
    if (node.type.name === "bulletList" && pos > 0) nestedListPos = pos;
  });
  expect(nestedListPos).toBeGreaterThan(0);
  expect(moveListItem(nestedEd, nestedListPos, 1, 0)).toBe(true);
  const outer = nestedEd.state.doc.firstChild!;
  expect(outer.childCount).toBe(2);
  expect(outer.child(1).textContent).toBe("Outer B");
  const nestedList = outer.child(0).child(1);
  expect(nestedList.child(0).textContent).toBe("Child 2");
  expect(nestedList.child(1).textContent).toBe("Child 1");
});

test("duplicateListItem and deleteListItem preserve schema validity for multi-item, nested, and single-item lists", () => {
  const ed = createEditor("- [x] Checked\n- [ ] Unchecked");
  expect(duplicateListItem(ed, 0, 0)).toBe(true);
  expect(ed.state.doc.firstChild!.childCount).toBe(3);
  expect(ed.state.doc.firstChild!.child(1).textContent).toBe("Checked");
  expect(ed.state.doc.firstChild!.child(1).attrs.checked).toBe(true);

  // Delete middle duplicated item
  expect(deleteListItem(ed, 0, 1)).toBe(true);
  expect(ed.state.doc.firstChild!.childCount).toBe(2);

  // Deleting the sole item of the sole top-level list leaves an empty paragraph
  const singleEd = createEditor("- Only item");
  expect(deleteListItem(singleEd, 0, 0)).toBe(true);
  expect(singleEd.state.doc.childCount).toBe(1);
  expect(singleEd.state.doc.firstChild!.type.name).toBe("paragraph");
  expect(singleEd.state.doc.firstChild!.textContent).toBe("");

  // Deleting the sole item of a nested list removes only the nested list
  const nestedEd = createEditor("- Parent\n  - Sole child");
  let nestedListPos = -1;
  nestedEd.state.doc.descendants((node, pos) => {
    if (node.type.name === "bulletList" && pos > 0) nestedListPos = pos;
  });
  expect(deleteListItem(nestedEd, nestedListPos, 0)).toBe(true);
  expect(nestedEd.state.doc.firstChild!.child(0).childCount).toBe(1);
  expect(nestedEd.state.doc.firstChild!.child(0).textContent).toBe("Parent");
});

test("convertListItemType converts a list item between bullet, ordered, and task lists and merges adjacent matching lists", () => {
  const ed = createEditor("- Alpha\n- Beta\n- Gamma");

  // Convert middle item Beta to orderedList -> splits into bullet, ordered, bullet
  expect(convertListItemType(ed, 0, 1, "orderedList")).toBe(true);
  expect(ed.state.doc.childCount).toBe(3);
  expect(ed.state.doc.child(0).type.name).toBe("bulletList");
  expect(ed.state.doc.child(1).type.name).toBe("orderedList");
  expect(ed.state.doc.child(1).child(0).textContent).toBe("Beta");
  expect(ed.state.doc.child(2).type.name).toBe("bulletList");

  // Convert top bullet Alpha to orderedList -> merges into the following orderedList
  expect(convertListItemType(ed, 0, 0, "orderedList")).toBe(true);
  expect(ed.state.doc.childCount).toBe(2);
  expect(ed.state.doc.child(0).type.name).toBe("orderedList");
  expect(ed.state.doc.child(0).childCount).toBe(2);
  expect(ed.state.doc.child(0).child(0).textContent).toBe("Alpha");
  expect(ed.state.doc.child(0).child(1).textContent).toBe("Beta");

  // Convert Alpha to taskList -> produces taskList with taskItem and round-trips through Markdown
  expect(convertListItemType(ed, 0, 0, "taskList")).toBe(true);
  expect(ed.state.doc.child(0).type.name).toBe("taskList");
  expect(ed.state.doc.child(0).child(0).type.name).toBe("taskItem");
  expect(ed.state.doc.child(0).child(0).attrs.checked).toBe(false);

  const encoded = encode(ed.state.doc);
  const roundTripped = decode(encoded, ed.schema);
  expect(roundTripped.child(0).type.name).toBe("taskList");
  expect(roundTripped.child(1).type.name).toBe("orderedList");
  expect(roundTripped.child(2).type.name).toBe("bulletList");

  // Converting taskItem back to bulletList drops taskItem checkbox wrapper
  expect(convertListItemType(ed, 0, 0, "bulletList")).toBe(true);
  expect(ed.state.doc.child(0).type.name).toBe("bulletList");
  expect(ed.state.doc.child(0).child(0).type.name).toBe("listItem");
});

test("resolveListItemFromElement resolves both regular listItem and TaskItem NodeView DOM nodes", () => {
  const ed = createEditor("- Bullet A\n- Bullet B\n\nTasks\n\n- [ ] Task 1\n- [x] Task 2");
  const items = Array.from(ed.view.dom.querySelectorAll("li"));
  expect(items).toHaveLength(4);

  const bulletB = resolveListItemFromElement(ed.view, items[1]!);
  expect(bulletB).toMatchObject({ listType: "bulletList", itemIndex: 1, siblingCount: 2, isTaskItem: false });

  const task2 = resolveListItemFromElement(ed.view, items[3]!);
  expect(task2).toMatchObject({ listType: "taskList", itemIndex: 1, siblingCount: 2, isTaskItem: true });
});
