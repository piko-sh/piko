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

import { describe, it, expect, beforeEach, afterEach, vi, MockInstance } from 'vitest';
import { PPElement, PropTypeDefinition } from '@/element';
import { dom } from '@/vdom';
import type { VirtualNode } from '@/vdom';
import { makeReactive, type ReactiveContext } from '@/reactivity';

vi.mock('@/core/PPFramework', () => ({
  PPFramework: {
    navigateTo: vi.fn(),
  },
}));

interface TestPropsState {
  stringProp?: string;
  numberProp?: number;
  booleanProp?: boolean;
  reflectedString?: string;
  reflectedNumber?: number;
  reflectedBoolean?: boolean;
  jsonProp?: { data: string } | null;
  nonReflectedProp?: string;
  propWithDefault?: string;
}

type ApplyHtmlAttributeToStateFn = PPElement['applyHtmlAttributeToState'];
type ReflectStatePropertyToAttributeFn = PPElement['reflectStatePropertyToAttribute'];
type TranslateAttributeValueFn = PPElement['translateAttributeValue'];
type ScheduleRenderFn = () => void;


class PropsAttrsTestElement extends PPElement {
  applyHtmlAttributeToStateSpy!: MockInstance<ApplyHtmlAttributeToStateFn>;
  reflectStatePropertyToAttributeSpy!: MockInstance<ReflectStatePropertyToAttributeFn>;
  translateAttributeValueSpy!: MockInstance<TranslateAttributeValueFn>;
  scheduleRenderSpy!: MockInstance<ScheduleRenderFn>;


  static override get propTypes(): Record<string, PropTypeDefinition> | undefined {
    return {
      stringProp: { type: 'string' },
      numberProp: { type: 'number' },
      booleanProp: { type: 'boolean' },
      reflectedString: { type: 'string', reflectToAttribute: true },
      reflectedNumber: { type: 'number', reflectToAttribute: true },
      reflectedBoolean: { type: 'boolean', reflectToAttribute: true },
      jsonProp: { type: 'json', reflectToAttribute: true },
      nonReflectedProp: { type: 'string', reflectToAttribute: false },
      propWithDefault: { type: 'string', default: 'default value' },
    };
  }

  constructor() {
    super();
  }

  public testSetup(initialState?: Partial<TestPropsState>) {
    const constructor = this.constructor as typeof PropsAttrsTestElement;
    const propTypes = constructor.propTypes || {};
    const programmaticDefaults = {} as Partial<TestPropsState>;

    for (const key of Object.keys(propTypes) as Array<keyof TestPropsState>) {
      const propDef = propTypes[key];
      if (propDef && propDef.default !== undefined) {
        programmaticDefaults[key] = typeof propDef.default === 'function'
          ? (propDef.default as () => any)()
          : propDef.default;
      }
    }

    const baseInitialState: TestPropsState = {
      stringProp: undefined,
      numberProp: undefined,
      booleanProp: undefined,
      reflectedString: 'initial reflected',
      reflectedNumber: 100,
      reflectedBoolean: true,
      jsonProp: { data: 'initial json' },
      nonReflectedProp: 'not reflected initial',
      propWithDefault: 'default value',
      ...programmaticDefaults,
      ...initialState,
    };

    super.init({
      state: makeReactive(baseInitialState, this as any) as Record<string, unknown>,
      $$initialState: { ...baseInitialState } as Record<string, unknown>,
    });

    this.applyHtmlAttributeToStateSpy = vi.spyOn(this as any, 'applyHtmlAttributeToState');
    this.reflectStatePropertyToAttributeSpy = vi.spyOn(this as any, 'reflectStatePropertyToAttribute');
    this.translateAttributeValueSpy = vi.spyOn(this as any, 'translateAttributeValue');
    this.scheduleRenderSpy = vi.spyOn(this as any, 'scheduleRender');
  }

  public testTranslateAttributeValue(typeHint: string, attributeValue: string | null, propertyName: string): any {
    return this['translateAttributeValue'](typeHint, attributeValue, propertyName);
  }
  public testApplyHtmlAttributeToState(propertyName: string, attributeValue: string | null) {
    this['applyHtmlAttributeToState'](propertyName, attributeValue);
  }
  public testReflectStatePropertyToAttribute(propertyName: string, propertyValue: any) {
    this['reflectStatePropertyToAttribute'](propertyName, propertyValue);
  }

  override renderVDOM(): VirtualNode {
    return dom.el('div', 'props-test-root', {
      'data-stringprop': this.state?.stringProp,
      'data-reflectedstring': this.state?.reflectedString
    });
  }

  override scheduleRender(): void {
    super.scheduleRender();
  }
}
customElements.define('props-attrs-test-element', PropsAttrsTestElement);


describe('PPElement Props and Attributes', () => {
  let element: PropsAttrsTestElement;
  let host: HTMLElement;

  beforeEach(() => {
    host = document.createElement('div');
    document.body.appendChild(host);
    element = document.createElement('props-attrs-test-element') as PropsAttrsTestElement;
  });

  afterEach(() => {
    vi.restoreAllMocks();
    if (element.parentNode) element.parentNode.removeChild(element);
    if (host.parentNode) host.parentNode.removeChild(host);
  });

  describe('static get observedAttributes()', () => {
    it('should correctly derive observedAttributes from propTypes with reflection', () => {
      const observed = PropsAttrsTestElement.observedAttributes;
      expect(observed).toContain('reflected-string');
      expect(observed).toContain('reflected-number');
      expect(observed).toContain('reflected-boolean');
      expect(observed).toContain('json-prop');

      expect(observed).toContain('string-prop');
      expect(observed).toContain('number-prop');
      expect(observed).toContain('boolean-prop');
      expect(observed).toContain('prop-with-default');

      expect(observed).not.toContain('non-reflected-prop');
    });
  });

  describe('translateAttributeValue()', () => {
    beforeEach(() => {
      element.testSetup();
    });

    it('should translate string attributes correctly', () => {
      expect(element.testTranslateAttributeValue('string', 'hello', 'stringProp')).toBe('hello');
      expect(element.testTranslateAttributeValue('string', '', 'stringProp')).toBe('');
    });

    it('should translate number attributes correctly', () => {
      expect(element.testTranslateAttributeValue('number', '123', 'numberProp')).toBe(123);
      expect(element.testTranslateAttributeValue('number', '123.45', 'numberProp')).toBe(123.45);
      const numDefault = (PropsAttrsTestElement.propTypes!['numberProp'] as PropTypeDefinition)?.default ?? 0;
      expect(element.testTranslateAttributeValue('number', 'invalid', 'numberProp')).toBe(numDefault);
    });

    it('should translate boolean attributes ("true", "false", empty string, absence)', () => {
      expect(element.testTranslateAttributeValue('boolean', 'true', 'booleanProp')).toBe(true);
      expect(element.testTranslateAttributeValue('boolean', '', 'booleanProp')).toBe(true);
      expect(element.testTranslateAttributeValue('boolean', 'false', 'booleanProp')).toBe(false);
      const boolDefault = (PropsAttrsTestElement.propTypes!['booleanProp'] as PropTypeDefinition)?.default ?? false;
      expect(element.testTranslateAttributeValue('boolean', null, 'booleanProp')).toBe(boolDefault);
    });

    it('should translate JSON attributes correctly', () => {
      const jsonObj = { data: 'value' };
      expect(element.testTranslateAttributeValue('json', JSON.stringify(jsonObj), 'jsonProp')).toEqual(jsonObj);
      const jsonDefault = (PropsAttrsTestElement.propTypes!['jsonProp'] as PropTypeDefinition)?.default ?? null;
      expect(element.testTranslateAttributeValue('json', 'not json', 'jsonProp')).toEqual(jsonDefault);
    });

    it('should return prop default value for null attribute if defined', () => {
      expect(element.testTranslateAttributeValue('string', null, 'propWithDefault')).toBe('default value');
    });
  });

  describe('attributeChangedCallback() & applyHtmlAttributeToState()', () => {
    beforeEach(() => {
      element.testSetup({ reflectedString: 'initial' });
      host.appendChild(element);
    });

    it('attributeChangedCallback should call applyHtmlAttributeToState for observed reflected attributes', () => {
      element.setAttribute('reflected-string', 'new value');
      expect(element.applyHtmlAttributeToStateSpy).toHaveBeenCalledWith('reflectedString', 'new value');
    });

    it('applyHtmlAttributeToState should update state and trigger scheduleRender if value changed', () => {
      element.scheduleRenderSpy.mockClear();
      element.testApplyHtmlAttributeToState('reflectedString', 'from apply');
      expect(element.state!.reflectedString).toBe('from apply');
      expect(element.scheduleRenderSpy).toHaveBeenCalled();
    });

    it('applyHtmlAttributeToState should not trigger scheduleRender if value is the same', () => {
      element.state!.reflectedString = 'same value';
      element.scheduleRenderSpy.mockClear();
      element.testApplyHtmlAttributeToState('reflectedString', 'same value');
      expect(element.scheduleRenderSpy).not.toHaveBeenCalled();
    });
  });

  describe('reflectStatePropertyToAttribute()', () => {
    beforeEach(() => {
      element.testSetup();
      host.appendChild(element);
    });

    it('should set string attribute when reflectedString state changes', () => {
      element.testReflectStatePropertyToAttribute('reflectedString', 'reflected value');
      expect(element.getAttribute('reflected-string')).toBe('reflected value');
    });

    it('should set number attribute (as string) when reflectedNumber state changes', () => {
      element.testReflectStatePropertyToAttribute('reflectedNumber', 789);
      expect(element.getAttribute('reflected-number')).toBe('789');
    });

    it('should add boolean attribute when true and remove when false', () => {
      element.testReflectStatePropertyToAttribute('reflectedBoolean', true);
      expect(element.hasAttribute('reflected-boolean')).toBe(true);

      element.testReflectStatePropertyToAttribute('reflectedBoolean', false);
      expect(element.hasAttribute('reflected-boolean')).toBe(false);
    });

    it('should set JSON attribute (as string) when jsonProp state changes', () => {
      const newJson = { data: "new json" };
      element.testReflectStatePropertyToAttribute('jsonProp', newJson);
      expect(element.getAttribute('json-prop')).toBe(JSON.stringify(newJson));
    });

    it('should remove attribute if reflected state property becomes null/undefined', () => {
      element.setAttribute('reflected-string', 'has value');
      element.testReflectStatePropertyToAttribute('reflectedString', undefined);
      expect(element.hasAttribute('reflected-string')).toBe(false);

      element.setAttribute('reflected-string', 'has value again');
      element.testReflectStatePropertyToAttribute('reflectedString', null);
      expect(element.hasAttribute('reflected-string')).toBe(false);
    });

    it('should not set attribute for non-reflected props', () => {
      element.testReflectStatePropertyToAttribute('nonReflectedProp', 'should not reflect');
      expect(element.hasAttribute('non-reflected-prop')).toBe(false);
    });
  });

  describe('End-to-End Syncing', () => {
    beforeEach(async () => {
      element.testSetup({ reflectedBoolean: false });
      host.appendChild(element);
      await new Promise(r => requestAnimationFrame(()=> setTimeout(r,0)));
      element.scheduleRenderSpy.mockClear();
    });

    it('setting a reflected attribute should update the state property', () => {
      element.setAttribute('reflected-boolean', 'true');
      expect(element.state!.reflectedBoolean).toBe(true);
    });

    it('setting a reflected state property should update the attribute after render', async () => {
      element.state!.reflectedBoolean = true;

      await new Promise(resolve => requestAnimationFrame(resolve));
      await new Promise(resolve => setTimeout(resolve, 0));

      expect(element.hasAttribute('reflected-boolean')).toBe(true);

      element.state!.reflectedBoolean = false;
      await new Promise(resolve => requestAnimationFrame(resolve));
      await new Promise(resolve => setTimeout(resolve, 0));
      expect(element.hasAttribute('reflected-boolean')).toBe(false);
    });

    it('default values should be applied if no attribute, and overridden by attributes during init', () => {
      const elWithDefault = document.createElement('props-attrs-test-element') as PropsAttrsTestElement;
      elWithDefault.setAttribute('prop-with-default', 'attr override during init');
      elWithDefault.testSetup({});

      expect(elWithDefault.state!.propWithDefault).toBe('attr override during init');

      const elWithDefaultOnly = document.createElement('props-attrs-test-element') as PropsAttrsTestElement;
      elWithDefaultOnly.testSetup({});
      expect(elWithDefaultOnly.state!.propWithDefault).toBe('default value');
    });
  });
});

class DefaultPropsFallbackTestElement extends PPElement {
  static override get propTypes(): Record<string, PropTypeDefinition> | undefined {
    return {
      modeProp: {type: 'string'},
      countProp: {type: 'number'},
      configProp: {type: 'json'},
    };
  }

  static override get defaultProps(): Record<string, unknown> {
    return {
      modeProp: 'grid',
      countProp: 60,
      configProp: {section: 'details'},
    };
  }

  constructor() {
    super();
  }

  public testTranslateAttributeValue(
    typeHint: string,
    attributeValue: string | null,
    propertyName: string
  ): unknown {
    return (this as unknown as {translateAttributeValue: TranslateAttributeValueFn})
      .translateAttributeValue(typeHint, attributeValue, propertyName);
  }

  override renderVDOM(): VirtualNode {
    return dom.el('div', 'defaults-fallback-test-root', {});
  }
}
customElements.define('defaults-fallback-test-element', DefaultPropsFallbackTestElement);

describe('PPElement defaultProps fallback', () => {
  let element: DefaultPropsFallbackTestElement;

  beforeEach(() => {
    element = document.createElement('defaults-fallback-test-element') as DefaultPropsFallbackTestElement;
    (element as unknown as {init: (ctx: unknown) => void}).init({
      state: makeReactive({}, element as unknown as object) as Record<string, unknown>,
      $$initialState: {},
    });
  });

  it('should fall back to defaultProps for string when propTypes has no default', () => {
    expect(element.testTranslateAttributeValue('string', null, 'modeProp')).toBe('grid');
  });

  it('should fall back to defaultProps for number when propTypes has no default', () => {
    expect(element.testTranslateAttributeValue('number', null, 'countProp')).toBe(60);
  });

  it('should fall back to defaultProps for json when propTypes has no default', () => {
    expect(element.testTranslateAttributeValue('json', null, 'configProp')).toEqual({section: 'details'});
  });

  it('should still fall back to type-empty when neither propTypes default nor defaultProps has the key', () => {
    expect(element.testTranslateAttributeValue('string', null, 'unknownProp')).toBe('');
  });
});

interface FieldState {
  label: string;
  error: boolean;
  error_text: string;
  supportingText: string;
}

class AliasFieldTestElement extends PPElement {
  static override get propTypes(): Record<string, PropTypeDefinition> | undefined {
    return {
      label: {type: 'string'},
      error: {type: 'boolean'},
      error_text: {type: 'string'},
      supportingText: {type: 'string'},
    };
  }

  override connectedCallback(): void {
    if (!this.$$ctx) {
      const initialState: FieldState = {label: '', error: false, error_text: '', supportingText: ''};
      this.init({
        state: makeReactive(initialState, this as unknown as ReactiveContext) as unknown as Record<string, unknown>,
        $$initialState: {...initialState},
      });
    }
    super.connectedCallback();
  }

  override renderVDOM(): VirtualNode {
    const state = this.state as unknown as FieldState;
    const text = state.error && state.error_text ? state.error_text : state.supportingText;
    return dom.el('span', 'r.0', {class: 'supporting'}, [dom.txt(String(text), 'r.0:txt')]);
  }
}
customElements.define('alias-field-test-element', AliasFieldTestElement);

function mountServerMarkup(html: string): AliasFieldTestElement {
  document.body.innerHTML = html;
  return document.body.firstElementChild as AliasFieldTestElement;
}

function stateOf(element: AliasFieldTestElement): FieldState {
  return element.state as unknown as FieldState;
}

function renderedText(element: AliasFieldTestElement): string {
  return element.shadowRoot?.querySelector('.supporting')?.textContent ?? '';
}

describe('PPElement attribute aliases', () => {
  afterEach(() => {
    document.body.innerHTML = '';
  });

  describe('authoring forms', () => {
    it.each([
      ['camelCase', '<alias-field-test-element supportingText="Hint" error_text="Bad"></alias-field-test-element>'],
      ['lowercased camelCase', '<alias-field-test-element supportingtext="Hint" errortext="Bad"></alias-field-test-element>'],
      ['kebab-case', '<alias-field-test-element supporting-text="Hint" error-text="Bad"></alias-field-test-element>'],
      ['snake_case', '<alias-field-test-element supporting_text="Hint" error_text="Bad"></alias-field-test-element>'],
    ])('should map %s attributes to the props', (_label, html) => {
      const element = mountServerMarkup(html);

      expect(stateOf(element).supportingText).toBe('Hint');
      expect(stateOf(element).error_text).toBe('Bad');
    });

    it('should reflect the authored value, not an empty string, to the canonical attribute', () => {
      const element = mountServerMarkup('<alias-field-test-element supportingText="Hint"></alias-field-test-element>');

      expect(element.getAttribute('supporting-text')).toBe('Hint');
      expect(element.getAttribute('supportingtext')).toBe('Hint');
    });

    it('should pick up later changes to a lowercased camelCase attribute', async () => {
      const element = mountServerMarkup('<alias-field-test-element supportingText="Hint"></alias-field-test-element>');

      element.setAttribute('supportingtext', 'New hint');
      await Promise.resolve();

      expect(stateOf(element).supportingText).toBe('New hint');
      expect(element.getAttribute('supporting-text')).toBe('New hint');
    });
  });

  describe('hydrating server-rendered bindings', () => {
    it('should keep a true :error binding and its :errorText through hydration', async () => {
      const element = mountServerMarkup('<alias-field-test-element error="" errortext="Username is required" supportingtext="Hint"></alias-field-test-element>');
      await Promise.resolve();

      expect(stateOf(element).error).toBe(true);
      expect(stateOf(element).error_text).toBe('Username is required');
      expect(renderedText(element)).toBe('Username is required');
      expect(element.hasAttribute('error')).toBe(true);
    });

    it('should hydrate a false :error binding, which the server omits, as no error', async () => {
      const element = mountServerMarkup('<alias-field-test-element errortext="Username is required" supportingtext="Hint"></alias-field-test-element>');
      await Promise.resolve();

      expect(stateOf(element).error).toBe(false);
      expect(renderedText(element)).toBe('Hint');
    });

    it('should follow a morph that sets the error after hydration', async () => {
      const element = mountServerMarkup('<alias-field-test-element supportingtext="Hint"></alias-field-test-element>');
      await Promise.resolve();

      element.setAttribute('errortext', 'Invalid email');
      element.setAttribute('error', '');
      await Promise.resolve();

      expect(stateOf(element).error).toBe(true);
      expect(renderedText(element)).toBe('Invalid email');
    });
  });

});
