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

package io.politepixels.piko.pwk

import com.intellij.openapi.fileTypes.PlainTextLanguage
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Test

class PeriwinkleLanguageTest {

    @Test
    fun `PeriwinkleLanguage has the id the language server mapping uses`() {
        assertEquals("Periwinkle", PeriwinkleLanguage.id)
        assertEquals("Periwinkle Schema", PeriwinkleLanguage.displayName)
    }

    @Test
    fun `PeriwinkleLanguage is a plain text dialect`() {
        assertSame(PlainTextLanguage.INSTANCE, PeriwinkleLanguage.baseLanguage)
    }

    @Test
    fun `PeriwinkleFileType opens pwk files as Periwinkle`() {
        assertSame(PeriwinkleLanguage, PeriwinkleFileType.language)
        assertEquals("pwk", PeriwinkleFileType.defaultExtension)
        assertEquals("Periwinkle Schema", PeriwinkleFileType.name)
        assertEquals("Periwinkle schema file", PeriwinkleFileType.description)
    }

    @Test
    fun `PeriwinkleCommenter only has line comments`() {
        val commenter = PeriwinkleCommenter()
        assertEquals("// ", commenter.lineCommentPrefix)
        assertNull(commenter.blockCommentPrefix)
        assertNull(commenter.blockCommentSuffix)
        assertNull(commenter.commentedBlockCommentPrefix)
        assertNull(commenter.commentedBlockCommentSuffix)
    }
}
