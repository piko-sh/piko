import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function recordSave(input) {
  return createActionBuilder("record.Save", input);
}
export const action = {
  record: {
    Save: recordSave
  }
};
registerActionFunction("record.Save", recordSave);
