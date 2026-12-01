import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function dataProcess(input) {
  return createActionBuilder("data.Process", input);
}
export const action = {
  data: {
    Process: dataProcess
  }
};
registerActionFunction("data.Process", dataProcess);
