import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function userCreate(input) {
  return createActionBuilder("user.Create", input);
}
export const action = {
  user: {
    Create: userCreate
  }
};
registerActionFunction("user.Create", userCreate);
