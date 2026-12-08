<?php

namespace App\Http\Requests;

use Illuminate\Foundation\Http\FormRequest;

class StoreServiceRequest extends FormRequest
{
    public function authorize(): bool
    {
        return true; // role is checked in the controller / policy
    }

    public function rules(): array
    {
        return [
            'name'             => ['required', 'string', 'min:3', 'max:80'],
            'description'      => ['nullable', 'string', 'max:500'],
            'duration_minutes' => ['required', 'integer', 'min:10', 'max:480'],
            'price'            => ['required', 'integer', 'min:0', 'max:100000'],
            'active'           => ['sometimes', 'boolean'],
        ];
    }
}
