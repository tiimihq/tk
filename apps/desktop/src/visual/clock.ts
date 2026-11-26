// The visual fixtures run at a fixed date, so "3 minutes ago" and calendar weeks draw the same on every run. Time still
// moves forward from that instant, so debouncing and timers behave as usual. Imported first by the fixture entry, before
// any fixture data stamps itself.
export const FIXED_NOW=Date.parse('2026-11-20T10:00:00.000Z');
const Real=Date,offset=FIXED_NOW-Real.now();
class FixedDate extends Real{
 constructor(...a:unknown[]){if(a.length===0)super(Real.now()+offset);else super(...(a as [string]))}
 static now(){return Real.now()+offset}
}
globalThis.Date=FixedDate as DateConstructor;
