import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function streamEvents(input) {
  return createActionBuilder("stream.Events", input);
}
export const action = {
  stream: {
    Events: streamEvents
  }
};
registerActionFunction("stream.Events", streamEvents);
