// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package generator_helpers

import (
	"encoding/base64"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

// EncodeActionPayloadBytes encodes an ActionPayload to a base64 URL-safe byte slice using
// zero-allocation encoding after pool warmup.
//
// This implementation works directly through the buffer pointer to prevent the slice
// header from escaping to the heap, achieving zero allocations when the buffer pool is
// warm.
//
// The returned buffer must be tracked by the caller for later release. Pass the result to
// DirectWriter.AppendPooledBytes() which will track and release it.
//
// Takes payload (pagecontract_dto.ActionPayload) which is the action payload to encode.
//
// Returns *[]byte which is a pooled buffer containing the base64-encoded payload, or nil
// on error.
func EncodeActionPayloadBytes(payload pagecontract_dto.ActionPayload) *[]byte {
	bufferPointer := ast_domain.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON(bufferPointer, &payload)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes0 encodes an ActionPayload with zero arguments. This avoids the
// slice allocation that occurs with the variadic form.
//
// Takes function (string) which is the function name to encode.
//
// Returns *[]byte which is a pooled buffer containing the base64-encoded payload, or nil
// on error.
func EncodeActionPayloadBytes0(function string) *[]byte {
	bufferPointer := ast_domain.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON0(bufferPointer, function)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes1 encodes an ActionPayload with one argument. This avoids the
// slice allocation that occurs with the variadic form.
//
// Takes function (string) which is the function name to encode.
// Takes argument0 (pagecontract_dto.ActionArgument) which is the first argument.
//
// Returns *[]byte which is a pooled buffer containing the base64-encoded payload, or nil
// on error.
func EncodeActionPayloadBytes1(function string, argument0 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := ast_domain.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON1(bufferPointer, function, &argument0)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes2 encodes an ActionPayload with two arguments. This avoids the
// slice allocation that occurs with the variadic form.
//
// Takes function (string) which is the function name to encode.
// Takes argument0 (pagecontract_dto.ActionArgument) which is the first argument.
// Takes argument1 (pagecontract_dto.ActionArgument) which is the second argument.
//
// Returns *[]byte which is a pooled buffer containing the base64-encoded payload, or nil
// on error.
func EncodeActionPayloadBytes2(function string, argument0, argument1 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := ast_domain.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON2(bufferPointer, function, &argument0, &argument1)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes3 encodes an ActionPayload with three arguments. This avoids
// the slice allocation that occurs with the variadic form.
//
// Takes function (string) which is the function name to encode.
// Takes argument0 (pagecontract_dto.ActionArgument) which is the first argument.
// Takes argument1 (pagecontract_dto.ActionArgument) which is the second argument.
// Takes argument2 (pagecontract_dto.ActionArgument) which is the third argument.
//
// Returns *[]byte which is a pooled buffer containing the base64-encoded payload, or nil
// on error.
func EncodeActionPayloadBytes3(function string, argument0, argument1, argument2 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := ast_domain.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON3(bufferPointer, function, &argument0, &argument1, &argument2)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes4 encodes an ActionPayload with four arguments. This avoids the
// slice allocation that occurs with the variadic form.
//
// Takes function (string) which is the function name to encode.
// Takes argument0 (pagecontract_dto.ActionArgument) which is the first argument.
// Takes argument1 (pagecontract_dto.ActionArgument) which is the second argument.
// Takes argument2 (pagecontract_dto.ActionArgument) which is the third argument.
// Takes argument3 (pagecontract_dto.ActionArgument) which is the fourth argument.
//
// Returns *[]byte which is a pooled buffer containing the base64-encoded payload, or nil
// on error.
func EncodeActionPayloadBytes4(function string, argument0, argument1, argument2, argument3 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := ast_domain.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON4(bufferPointer, function, &argument0, &argument1, &argument2, &argument3)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytesArena is the arena-aware version of EncodeActionPayloadBytes.
//
// Takes arena (*ast_domain.RenderArena) which provides the byte buffer.
// Takes payload (pagecontract_dto.ActionPayload) which contains the action data.
//
// Returns *[]byte which contains the base64-encoded JSON payload.
func EncodeActionPayloadBytesArena(arena *ast_domain.RenderArena, payload pagecontract_dto.ActionPayload) *[]byte {
	bufferPointer := arena.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON(bufferPointer, &payload)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes0Arena is the arena-aware version of EncodeActionPayloadBytes0.
//
// Takes arena (*ast_domain.RenderArena) which provides the memory arena for buffer
// allocation.
// Takes function (string) which specifies the function name to encode.
//
// Returns *[]byte which contains the base64-encoded JSON payload.
func EncodeActionPayloadBytes0Arena(arena *ast_domain.RenderArena, function string) *[]byte {
	bufferPointer := arena.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON0(bufferPointer, function)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes1Arena is the arena-aware version of EncodeActionPayloadBytes1.
//
// Takes arena (*ast_domain.RenderArena) which provides the byte buffer pool.
// Takes function (string) which specifies the action function name.
// Takes argument0 (pagecontract_dto.ActionArgument) which contains the action argument.
//
// Returns *[]byte which contains the base64-encoded JSON payload.
func EncodeActionPayloadBytes1Arena(arena *ast_domain.RenderArena, function string, argument0 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := arena.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON1(bufferPointer, function, &argument0)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes2Arena is the arena-aware version of EncodeActionPayloadBytes2.
//
// Takes arena (*ast_domain.RenderArena) which provides the byte buffer pool.
// Takes function (string) which specifies the action function name.
// Takes argument0 (pagecontract_dto.ActionArgument) which is the first action argument.
// Takes argument1 (pagecontract_dto.ActionArgument) which is the second action argument.
//
// Returns *[]byte which contains the base64-encoded JSON payload.
func EncodeActionPayloadBytes2Arena(arena *ast_domain.RenderArena, function string, argument0, argument1 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := arena.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON2(bufferPointer, function, &argument0, &argument1)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes3Arena is the arena-aware version of EncodeActionPayloadBytes3.
//
// Takes arena (*ast_domain.RenderArena) which provides buffer allocation.
// Takes function (string) which specifies the action function name.
// Takes argument0 (pagecontract_dto.ActionArgument) which is the first action argument.
// Takes argument1 (pagecontract_dto.ActionArgument) which is the second action argument.
// Takes argument2 (pagecontract_dto.ActionArgument) which is the third action argument.
//
// Returns *[]byte which contains the base64-encoded JSON payload.
func EncodeActionPayloadBytes3Arena(arena *ast_domain.RenderArena, function string, argument0, argument1, argument2 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := arena.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON3(bufferPointer, function, &argument0, &argument1, &argument2)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// EncodeActionPayloadBytes4Arena is the arena-aware version of EncodeActionPayloadBytes4.
//
// Takes arena (*ast_domain.RenderArena) which provides the byte buffer pool.
// Takes function (string) which specifies the action function name.
// Takes argument0 (pagecontract_dto.ActionArgument) which is the first action argument.
// Takes argument1 (pagecontract_dto.ActionArgument) which is the second action argument.
// Takes argument2 (pagecontract_dto.ActionArgument) which is the third action argument.
// Takes argument3 (pagecontract_dto.ActionArgument) which is the fourth action argument.
//
// Returns *[]byte which contains the base64-encoded JSON payload.
func EncodeActionPayloadBytes4Arena(arena *ast_domain.RenderArena, function string, argument0, argument1, argument2, argument3 pagecontract_dto.ActionArgument) *[]byte {
	bufferPointer := arena.GetByteBuf()
	*bufferPointer = (*bufferPointer)[:0]

	encodePayloadJSON4(bufferPointer, function, &argument0, &argument1, &argument2, &argument3)
	encodeBase64InPlace(bufferPointer)

	return bufferPointer
}

// encodePayloadJSON builds the JSON representation directly into the buffer.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append JSON data to.
// Takes payload (*pagecontract_dto.ActionPayload) which contains the function name and
// arguments to encode.
func encodePayloadJSON(bufferPointer *[]byte, payload *pagecontract_dto.ActionPayload) {
	ast_domain.EncodeActionPayloadJSON(bufferPointer, payload)
}

// encodeBase64InPlace performs base64 encoding in-place within the buffer.
//
// Takes bufferPointer (*[]byte) which points to the buffer to encode and resize.
func encodeBase64InPlace(bufferPointer *[]byte) {
	jsonLen := len(*bufferPointer)
	encodedLen := base64.RawURLEncoding.EncodedLen(jsonLen)
	totalLen := jsonLen + encodedLen

	if cap(*bufferPointer) < totalLen {
		expandBuffer(bufferPointer, jsonLen, totalLen)
	} else {
		*bufferPointer = (*bufferPointer)[:totalLen]
	}

	base64.RawURLEncoding.Encode((*bufferPointer)[jsonLen:], (*bufferPointer)[:jsonLen])

	copy(*bufferPointer, (*bufferPointer)[jsonLen:])
	*bufferPointer = (*bufferPointer)[:encodedLen]
}

// expandBuffer grows the buffer when more space is needed.
//
// This handles the rare case where the buffer must expand. The old buffer is not returned
// to the pool because bufferPointer was obtained from the pool and will be reassigned.
// Returning it would allow another goroutine to Get it, and the subsequent reassignment
// would corrupt their data. The old slice's underlying array will be garbage collected.
//
// Takes bufferPointer (*[]byte) which points to the buffer to expand.
// Takes jsonLen (int) which specifies how many bytes to copy from the original.
// Takes totalLen (int) which specifies the new buffer size.
func expandBuffer(bufferPointer *[]byte, jsonLen, totalLen int) {
	newBuf := make([]byte, totalLen)
	copy(newBuf, (*bufferPointer)[:jsonLen])
	*bufferPointer = newBuf
}

// encodePayloadJSON0 builds JSON for a payload with zero arguments.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append JSON data to.
// Takes function (string) which specifies the function name to encode.
func encodePayloadJSON0(bufferPointer *[]byte, function string) {
	ast_domain.EncodeActionPayloadOpenJSON(bufferPointer, function)
	ast_domain.EncodeActionPayloadCloseJSON(bufferPointer)
}

// encodePayloadJSON1 builds JSON for a payload with one argument.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append the JSON to.
// Takes function (string) which is the function name to include in the payload.
// Takes argument0 (*pagecontract_dto.ActionArgument) which is the argument to encode.
func encodePayloadJSON1(bufferPointer *[]byte, function string, argument0 *pagecontract_dto.ActionArgument) {
	ast_domain.EncodeActionPayloadOpenJSON(bufferPointer, function)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument0, true)
	ast_domain.EncodeActionPayloadCloseJSON(bufferPointer)
}

// encodePayloadJSON2 builds JSON for a payload with two arguments.
//
// Takes bufferPointer (*[]byte) which receives the encoded JSON output.
// Takes function (string) which specifies the function name in the payload.
// Takes argument0 (*pagecontract_dto.ActionArgument) which provides the first argument.
// Takes argument1 (*pagecontract_dto.ActionArgument) which provides the second argument.
func encodePayloadJSON2(bufferPointer *[]byte, function string, argument0, argument1 *pagecontract_dto.ActionArgument) {
	ast_domain.EncodeActionPayloadOpenJSON(bufferPointer, function)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument0, true)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument1, false)
	ast_domain.EncodeActionPayloadCloseJSON(bufferPointer)
}

// encodePayloadJSON3 builds JSON for a payload with three arguments.
//
// Takes bufferPointer (*[]byte) which receives the encoded JSON output.
// Takes function (string) which specifies the function name in the payload.
// Takes argument0 (*pagecontract_dto.ActionArgument) which provides the first argument.
// Takes argument1 (*pagecontract_dto.ActionArgument) which provides the second argument.
// Takes argument2 (*pagecontract_dto.ActionArgument) which provides the third argument.
func encodePayloadJSON3(bufferPointer *[]byte, function string, argument0, argument1, argument2 *pagecontract_dto.ActionArgument) {
	ast_domain.EncodeActionPayloadOpenJSON(bufferPointer, function)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument0, true)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument1, false)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument2, false)
	ast_domain.EncodeActionPayloadCloseJSON(bufferPointer)
}

// encodePayloadJSON4 builds JSON for a payload with four arguments.
//
// Takes bufferPointer (*[]byte) which is the buffer to append the JSON to.
// Takes function (string) which is the function name to encode.
// Takes argument0 (*pagecontract_dto.ActionArgument) which is the first argument.
// Takes argument1 (*pagecontract_dto.ActionArgument) which is the second argument.
// Takes argument2 (*pagecontract_dto.ActionArgument) which is the third argument.
// Takes argument3 (*pagecontract_dto.ActionArgument) which is the fourth argument.
func encodePayloadJSON4(bufferPointer *[]byte, function string, argument0, argument1, argument2, argument3 *pagecontract_dto.ActionArgument) {
	ast_domain.EncodeActionPayloadOpenJSON(bufferPointer, function)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument0, true)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument1, false)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument2, false)
	ast_domain.EncodeActionArgumentJSON(bufferPointer, argument3, false)
	ast_domain.EncodeActionPayloadCloseJSON(bufferPointer)
}
