import { expect, test } from "vitest";
import { snoozeTimeError } from "./inbox-snooze-dialog";

const now = new Date(2026, 11, 6, 15, 30);

test("a picked snooze time must be in the future and within a year", () => {
  expect(snoozeTimeError("", now)).toBe("inboxSnoozeTimeRequired");
  expect(snoozeTimeError("not a time", now)).toBe("inboxSnoozeTimeRequired");
  expect(snoozeTimeError("2026-12-06T15:30", now)).toBe("inboxSnoozeTimePast");
  expect(snoozeTimeError("2026-12-06T15:31", now)).toBeUndefined();
  expect(snoozeTimeError("2027-12-06T15:29", now)).toBeUndefined();
  expect(snoozeTimeError("2027-12-07T15:31", now)).toBe("inboxSnoozeTimeTooFar");
});
