<?php

namespace App\Http\Requests;

use Illuminate\Foundation\Http\FormRequest;

class BookAppointmentRequest extends FormRequest
{
    public function authorize(): bool
    {
        return true;
    }

    public function rules(): array
    {
        return [
            // service_id is required only when booking; for reschedule only the new time is sent
            'service_id' => [$this->isMethod('POST') ? 'required' : 'prohibited', 'integer', 'exists:services,id'],
            'notes'      => ['nullable', 'string', 'max:300'],
            'starts_at'  => ['required', 'date_format:Y-m-d H:i', 'after:now'],
        ];
    }
}
