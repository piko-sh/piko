import { createActionBuilder, registerActionFunction } from "/_piko/dist/ppframework.core.es.js";
export function userRegister(input) {
  return createActionBuilder("user.Register", input);
}
export const action = {
  user: {
    Register: userRegister
  }
};
registerActionFunction("user.Register", userRegister);
