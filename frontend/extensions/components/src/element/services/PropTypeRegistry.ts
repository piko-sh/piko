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

import type {PropTypeDefinition} from "../types";

/**
 * Manages property type definitions and attribute name derivation.
 */
export interface PropTypeRegistry {
    /** Gets the prop type definition for a property. */
    get(propertyName: string): PropTypeDefinition | undefined;

    /** Gets all registered property names. */
    getPropertyNames(): string[];

    /**
     * Lists the observed names and aliases for registered
     * properties.
     */
    deriveObservedAttributes(): string[];

    /** Gets the default value for a property, evaluating factory functions to produce fresh values. */
    getDefaultValue(propertyName: string): unknown;

    /** Returns whether a property should reflect to attributes. */
    shouldReflect(propertyName: string): boolean;

    /** Converts a property name to attribute name (camelCase to kebab-case). */
    propertyToAttributeName(propertyName: string): string;

    /**
     * Resolves a reflected attribute name or an unambiguous
     * alias.
     */
    attributeToPropertyName(attributeName: string): string;
}

/**
 * Options for creating a PropTypeRegistry.
 */
export interface PropTypeRegistryOptions {
    /** Property type definitions map. */
    propTypes: Record<string, PropTypeDefinition> | undefined;
}

/**
 * Converts a property name to attribute name (camelCase to kebab-case).
 *
 * @param propertyName - The camelCase property name.
 * @returns The kebab-case attribute name.
 */
export function propertyToAttributeName(propertyName: string): string {
    return propertyName.replace(/[A-Z]/g, (match) => `-${match.toLowerCase()}`);
}

/**
 * Splits a property name into lowercase words at case or separator
 * boundaries.
 *
 * @param propertyName - The property name, such as `supportingText` or `prefix_text`.
 * @returns The lowercase words, such as `['supporting', 'text']`.
 */
function propertyNameWords(propertyName: string): string[] {
    return propertyName
        .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
        .split(/[-_]+/)
        .filter(word => word !== '')
        .map(word => word.toLowerCase());
}

/**
 * Lists the spellings accepted for a property's attribute.
 * The reflected name comes first, followed by aliases such as the lowercase form HTML
 * produces from a camelCase name.
 *
 * @param propertyName - The property name.
 * @returns The attribute names, without duplicates.
 */
export function attributeNamesForProperty(propertyName: string): string[] {
    const words = propertyNameWords(propertyName);
    return [...new Set([
        propertyToAttributeName(propertyName),
        propertyName.toLowerCase(),
        words.join('-'),
        words.join('_'),
        words.join('')
    ])];
}

/**
 * Maps accepted attribute names to registered properties.
 * Reflected names take precedence. An alias shared by multiple properties is omitted.
 *
 * @param propTypes - The registered property type definitions.
 * @returns The map from every accepted attribute name to its property.
 */
function buildAttributeLookup(propTypes: Partial<Record<string, PropTypeDefinition>>): Map<string, string> {
    const names = new Map<string, string>();
    const owners = new Map<string, string[]>();
    for (const propName in propTypes) {
        for (const alias of attributeNamesForProperty(propName).slice(1)) {
            const aliasOwners = owners.get(alias) ?? [];
            if (!aliasOwners.includes(propName)) {
                aliasOwners.push(propName);
            }
            owners.set(alias, aliasOwners);
            names.set(alias, propName);
        }
    }
    for (const [alias, aliasOwners] of owners) {
        if (aliasOwners.length > 1) {
            names.delete(alias);
        }
    }
    for (const propName in propTypes) {
        names.set(propertyToAttributeName(propName), propName);
    }
    return names;
}

/**
 * Looks up an attribute name, then converts unknown kebab-case
 * names to camelCase.
 *
 * @param attributeName - The attribute name as the element holds it.
 * @param lookup - The map from accepted attribute names to property names.
 * @returns The property name.
 */
function attributeToPropertyNameFn(attributeName: string, lookup: Map<string, string>): string {
    return lookup.get(attributeName)
        ?? lookup.get(attributeName.toLowerCase())
        ?? attributeName.replace(/-([a-z])/g, (_match, letter: string) => letter.toUpperCase());
}

/**
 * Checks whether a property should reflect its value to an HTML attribute.
 *
 * An explicit `reflectToAttribute` setting always wins. Otherwise,
 * underscore-prefixed properties are treated as internal component state and do
 * not reflect, and primitive types (string, number, boolean) reflect by default.
 *
 * @param propertyName - The property name (used for the `_` internal-state convention).
 * @param propDef - The property type definition to check.
 * @returns Whether the property should reflect to an attribute.
 */
export function shouldReflectProperty(propertyName: string, propDef: PropTypeDefinition | undefined): boolean {
    if (!propDef) {
        return false;
    }
    if (propDef.reflectToAttribute === true) {
        return true;
    }
    if (propDef.reflectToAttribute === false) {
        return false;
    }
    if (propertyName.startsWith("_")) {
        return false;
    }
    return propDef.type === "string" || propDef.type === "number" || propDef.type === "boolean";
}

/**
 * Creates a PropTypeRegistry for managing property type definitions.
 *
 * @param options - Configuration options including prop type definitions.
 * @returns A new PropTypeRegistry instance.
 */
export function createPropTypeRegistry(options: PropTypeRegistryOptions): PropTypeRegistry {
    const propTypes: Partial<Record<string, PropTypeDefinition>> = options.propTypes ?? {};
    const attributeLookup = buildAttributeLookup(propTypes);

    return {
        get(propertyName: string): PropTypeDefinition | undefined {
            return propTypes[propertyName];
        },

        getPropertyNames(): string[] {
            return Object.keys(propTypes);
        },

        deriveObservedAttributes(): string[] {
            const attributesToObserve: string[] = [];
            for (const propName in propTypes) {
                const propDef = propTypes[propName];
                if (shouldReflectProperty(propName, propDef)) {
                    attributesToObserve.push(...attributeNamesForProperty(propName).filter(name => attributeLookup.get(name) === propName));
                }
            }
            return attributesToObserve;
        },

        getDefaultValue(propertyName: string): unknown {
            const propDef = propTypes[propertyName];
            if (propDef?.default === undefined) {
                return undefined;
            }
            return typeof propDef.default === "function"
                ? (propDef.default as () => unknown)()
                : propDef.default;
        },

        shouldReflect(propertyName: string): boolean {
            return shouldReflectProperty(propertyName, propTypes[propertyName]);
        },

        propertyToAttributeName,

        attributeToPropertyName(attributeName: string): string {
            return attributeToPropertyNameFn(attributeName, attributeLookup);
        },
    };
}
