package common

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"
)

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

// deepCopyPlanCache maps a reflect.Type to the copier that clones values of
// that type. Building plans once and caching them replaces the per-call
// reflection walk of a generic copier, which dominates request setup for large
// prompts and Responses inputs.
var deepCopyPlanCache sync.Map // reflect.Type -> valueCopier

type valueCopier func(dst, src reflect.Value)

func deepCopyPlan(t reflect.Type) valueCopier {
	if cached, ok := deepCopyPlanCache.Load(t); ok {
		return cached.(valueCopier)
	}
	plan := buildDeepCopyPlan(t)
	actual, _ := deepCopyPlanCache.LoadOrStore(t, plan)
	return actual.(valueCopier)
}

func isScalarKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64,
		reflect.Complex64, reflect.Complex128,
		reflect.String:
		return true
	}
	return false
}

func buildDeepCopyPlan(t reflect.Type) valueCopier {
	switch t.Kind() {
	case reflect.Ptr:
		elemType := t.Elem()
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.Set(reflect.Zero(t))
				return
			}
			elem := reflect.New(elemType)
			deepCopyPlan(elemType)(elem.Elem(), src.Elem())
			dst.Set(elem)
		}
	case reflect.Slice:
		elemType := t.Elem()
		if elemType.Kind() == reflect.Uint8 {
			if t == rawMessageType {
				// Large Responses inputs are json.RawMessage; clone them with the
				// typed fast path instead of the reflection helpers.
				return func(dst, src reflect.Value) {
					if src.IsNil() {
						dst.Set(reflect.Zero(t))
						return
					}
					dst.Set(reflect.ValueOf(slices.Clone(src.Interface().(json.RawMessage))))
				}
			}
			return func(dst, src reflect.Value) {
				if src.IsNil() {
					dst.Set(reflect.Zero(t))
					return
				}
				out := reflect.MakeSlice(t, src.Len(), src.Len())
				if src.Len() > 0 {
					copy(out.Bytes(), src.Bytes())
				}
				dst.Set(out)
			}
		}
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.Set(reflect.Zero(t))
				return
			}
			out := reflect.MakeSlice(t, src.Len(), src.Len())
			elemPlan := deepCopyPlan(elemType)
			for i := 0; i < src.Len(); i++ {
				elemPlan(out.Index(i), src.Index(i))
			}
			dst.Set(out)
		}
	case reflect.Array:
		elemType := t.Elem()
		return func(dst, src reflect.Value) {
			elemPlan := deepCopyPlan(elemType)
			for i := 0; i < src.Len(); i++ {
				elemPlan(dst.Index(i), src.Index(i))
			}
		}
	case reflect.Map:
		keyType, elemType := t.Key(), t.Elem()
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.Set(reflect.Zero(t))
				return
			}
			out := reflect.MakeMapWithSize(t, src.Len())
			keyPlan := deepCopyPlan(keyType)
			elemPlan := deepCopyPlan(elemType)
			iter := src.MapRange()
			for iter.Next() {
				key := reflect.New(keyType).Elem()
				keyPlan(key, iter.Key())
				elem := reflect.New(elemType).Elem()
				elemPlan(elem, iter.Value())
				out.SetMapIndex(key, elem)
			}
			dst.Set(out)
		}
	case reflect.Struct:
		type structFieldPlan struct {
			index int
			copy  valueCopier
		}
		fields := make([]structFieldPlan, 0, t.NumField())
		shallowOnly := false
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			if field.PkgPath != "" {
				// Unexported fields cannot be set through reflection; value-copy
				// the whole struct instead (e.g. time.Time, which is immutable).
				shallowOnly = true
				break
			}
			fields = append(fields, structFieldPlan{index: i, copy: deepCopyPlan(field.Type)})
		}
		if shallowOnly {
			return func(dst, src reflect.Value) {
				dst.Set(src)
			}
		}
		return func(dst, src reflect.Value) {
			for _, field := range fields {
				field.copy(dst.Field(field.index), src.Field(field.index))
			}
		}
	case reflect.Interface:
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.Set(reflect.Zero(t))
				return
			}
			value := src.Elem()
			if isScalarKind(value.Kind()) {
				dst.Set(src)
				return
			}
			cloned := reflect.New(value.Type()).Elem()
			deepCopyPlan(value.Type())(cloned, value)
			dst.Set(cloned)
		}
	default:
		return func(dst, src reflect.Value) {
			dst.Set(src)
		}
	}
}

func DeepCopy[T any](src *T) (*T, error) {
	if src == nil {
		return nil, fmt.Errorf("copy source cannot be nil")
	}
	var dst T
	deepCopyPlan(reflect.TypeOf(&dst).Elem())(reflect.ValueOf(&dst).Elem(), reflect.ValueOf(src).Elem())
	return &dst, nil
}
