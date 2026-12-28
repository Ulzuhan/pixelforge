import assert from "node:assert/strict";
import test from "node:test";
import { batchFileName } from "../../src/components/tool/format.ts";

test("repeated inputs have distinct names in either tool", () => {
  for (const [mode, suffix] of [["vectorize", ".svg"], ["removebg", "-nobg.png"]]) {
    const names = [];
    for (let position = 1; position <= 12; position++) {
      const name = batchFileName("Photo.jpg", mode, position, names);
      assert.equal(name, String(position).padStart(2, "0") + "-Photo" + suffix);
      names.push(name);
    }
  }
});

test("removing a failed row and retrying a neighbour cannot overwrite a ready file", () => {
  const ready = ["02-Foto.svg", "03-Foto.svg"];
  assert.equal(batchFileName("foto.png", "vectorize", 3, ready), "04-foto.svg");
  assert.equal(batchFileName("Foto.png", "vectorize", 2, ready), "04-Foto.svg");
  assert.equal(batchFileName("Foto.png", "vectorize", 1, ready), "01-Foto.svg");
  assert.deepEqual(ready, ["02-Foto.svg", "03-Foto.svg"]);
});

test("names stay flat, normalised and bounded even with combining marks and long stems", () => {
  const first = batchFileName("Cafe\u0301.png", "removebg", 2, []);
  assert.equal(first, "02-Café-nobg.png");
  assert.equal(batchFileName("CAFÉ.jpg", "removebg", 2, [first]), "03-CAFÉ-nobg.png");
  assert.equal(batchFileName("一/二\\三?.jpg", "vectorize", 1, []), "01-一_二_三_.svg");
  assert.equal(batchFileName("𐐀".repeat(60) + ".png", "vectorize", 1, []), "01-" + "𐐀".repeat(48) + ".svg");
});
